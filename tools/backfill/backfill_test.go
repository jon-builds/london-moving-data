package main

import (
	"archive/tar"
	"bytes"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

const metresPerDegree = earth * math.Pi / 180

// A straight road due north from 51.5, with stops every 500 m.
func straight() map[string]*Route {
	stops := []Stop{{"A", 0}, {"B", 500}, {"C", 1000}, {"D", 1500}, {"E", 2000}}
	return map[string]*Route{"1|outbound": newRoute(2000, stops, [][2]float64{{51.5, 0}, {51.5 + 2000/metresPerDegree, 0}})}
}

func at(t int64, metres, aside float64) Position {
	return Position{T: t, Line: "1", Dir: "outbound", Trip: "x", Lat: 51.5 + metres/metresPerDegree,
		Lon: aside / (metresPerDegree * math.Cos(51.5*math.Pi/180))}
}

func follow(ps ...Position) *Tally {
	y, trip := newTally(), 0
	y.follow(ps, straight(), &trip)
	return y
}

func total(y *Tally) (b Bucket) {
	for _, h := range y.Buckets["1"] {
		for i := range b {
			b[i] += h[i]
		}
	}
	return b
}

func drive(from, to, t0 int64) (ps []Position) { // 5 m/s, a report every 30 s
	for d := from; d <= to; d += 150 {
		ps = append(ps, at(t0+(d-from)/5, float64(d), 0))
	}
	return ps
}

func TestSteadyBus(t *testing.T) {
	b := total(follow(drive(0, 2100, 0)...))
	// Timed from A to D: the last stop is where the trip ends.
	if b[2] != 3 || math.Abs(b[0]-1500) > 1 || math.Abs(b[0]/b[1]-5) > 0.05 {
		t.Fatalf("got %v", b)
	}
}

func TestWaitingAtTheFirstStopIsNotTimed(t *testing.T) {
	ps := []Position{at(0, 0, 0), at(300, 0, 0), at(550, 0, 0)}
	b := total(follow(append(ps, drive(150, 2100, 580)...)...))
	if math.Abs(b[0]/b[1]-5) > 0.1 {
		t.Fatalf("got %v", b)
	}
}

func TestStandingAtAMiddleStopIsTimed(t *testing.T) {
	ps := drive(0, 600, 0)
	ps = append(ps, at(300, 600, 0))
	b := total(follow(append(ps, drive(750, 2100, 330)...)...))
	if math.Abs(b[1]-(300+180)) > 5 {
		t.Fatalf("got %v", b)
	}
}

func TestDiversionStartsTimingAgain(t *testing.T) {
	ps := drive(0, 600, 0)
	for i := int64(1); i <= 8; i++ {
		ps = append(ps, at(120+30*i, 700, 400))
	}
	y := follow(append(ps, drive(1200, 2100, 400)...)...)
	if b := total(y); b[2] != 1 { // only A to B; C was passed off the route and D is the first stop after it
		t.Fatalf("got %v", b)
	}
	if s := y.Seen["1"]; s[1] != 9 { // the 8, and the last report, 100 m beyond the end of the road
		t.Fatalf("off the route %v", s)
	}
}

func TestLongGapAndNewTripStartAgain(t *testing.T) {
	late := drive(750, 2100, 2000)
	if b := total(follow(append(drive(0, 600, 0), late...)...)); b[2] != 2 {
		t.Fatalf("gap: %v", b)
	}
	other := drive(750, 2100, 150)
	for i := range other {
		other[i].Trip = "y"
	}
	if b := total(follow(append(drive(0, 600, 0), other...)...)); b[2] != 2 {
		t.Fatalf("trip: %v", b)
	}
}

func TestUnknownRouteIsCounted(t *testing.T) {
	p := at(0, 0, 0)
	p.Line = "999"
	if y := follow(p); y.Unmapped["999"] != 1 || len(y.Buckets) != 0 {
		t.Fatalf("%+v", y)
	}
}

func activity(op, reg, at string) string {
	return "<VehicleActivity><RecordedAtTime>" + at + "</RecordedAtTime><DirectionRef>2</DirectionRef><PublishedLineName>N29</PublishedLineName><OperatorRef>" +
		op + "</OperatorRef><Longitude>-0.1</Longitude><Latitude>51.5</Latitude><VehicleJourneyRef>7</VehicleJourneyRef><VehicleRef>" + reg + "</VehicleRef></VehicleActivity>"
}

func archiveOf(files map[string]string) []byte {
	var b bytes.Buffer
	z, _ := zstd.NewWriter(&b)
	w := tar.NewWriter(z)
	for n, s := range files {
		w.WriteHeader(&tar.Header{Name: n, Size: int64(len(s)), Mode: 0o644, Typeflag: tar.TypeReg})
		io.WriteString(w, s)
	}
	w.Close()
	z.Close()
	return b.Bytes()
}

func TestReadDay(t *testing.T) {
	one := "<Siri>" + activity("BNSM", "OTHER", "2026-06-10T09:00:00+00:00") + activity("TFLO", "BUS1", "2026-06-10T09:00:00+00:00")
	data := archiveOf(map[string]string{
		"sirivm-20260610T090001.xml": one, "x/sirivm-20260610T090031.xml": one + activity("TFLO", "BUS1", "2026-06-10T10:00:30+01:00"),
		"sirivm-20260610T100001.xml": "<!DOCTYPE html><html>sorry</html>"})
	buses, hours, err := readDay(bytes.NewReader(data))
	if err != nil || len(buses) != 1 || len(buses["BUS1"]) != 2 {
		t.Fatalf("%v %v", buses, err)
	}
	if p := buses["BUS1"][0]; p.Line != "n29" || p.Dir != "inbound" || p.Trip != "7" {
		t.Fatalf("%+v", p)
	}
	h := time.Date(2026, 6, 10, 9, 0, 0, 0, time.UTC).Unix() / 3600
	if *hours[h] != (Snapshots{2, 0}) || *hours[h+1] != (Snapshots{1, 1}) {
		t.Fatalf("%v %v", hours[h], hours[h+1])
	}
	if _, _, err := readDay(bytes.NewReader(data[:len(data)-40])); err == nil {
		t.Fatal("an archive cut short must be an error")
	}
}

func TestDownloadCarriesOnAfterADrop(t *testing.T) {
	body, asks := strings.Repeat("0123456789", 1000), 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asks++
		var from int
		if fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from); from > 0 {
			w.Header().Set("Content-Length", fmt.Sprint(len(body)-from))
			w.WriteHeader(http.StatusPartialContent)
			io.WriteString(w, body[from:])
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(body)))
		io.WriteString(w, body[:4000]) // the server then drops the connection
	}))
	defer s.Close()
	r, err := openURL(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	r.wait = time.Millisecond
	got, err := io.ReadAll(r)
	if err != nil || string(got) != body || asks != 2 {
		t.Fatalf("%d bytes, %d asks, %v", len(got), asks, err)
	}
}
