package main

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
)

// Position is one report of where a bus was.
type Position struct {
	T               int64 // when the bus reported it, Unix seconds
	Line, Dir, Trip string
	Lat, Lon        float64
}

// Snapshots counts the archive's files for one hour: how many there were, and how many could not be used.
type Snapshots struct{ Files, Bad int }

// resumingBody reads a URL to the end, asking again from where it stopped if the connection drops.
type resumingBody struct {
	url   string
	body  io.ReadCloser
	at    int64
	size  int64
	tries int
	wait  time.Duration
}

func openURL(url string) (*resumingBody, error) {
	r := &resumingBody{url: url, size: -1, wait: 10 * time.Second}
	return r, r.connect()
}

func (r *resumingBody) connect() error {
	req, err := http.NewRequest("GET", r.url, nil)
	if err != nil {
		return err
	}
	if r.at > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", r.at))
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	if r.at > 0 && res.StatusCode != http.StatusPartialContent || r.at == 0 && res.StatusCode != http.StatusOK {
		res.Body.Close()
		return fmt.Errorf("%s answered %s", r.url, res.Status)
	}
	if r.at == 0 {
		r.size = res.ContentLength
	}
	r.body = res.Body
	return nil
}

func (r *resumingBody) Read(p []byte) (int, error) {
	for {
		var n int
		err := errors.New("not connected")
		if r.body != nil {
			n, err = r.body.Read(p)
			r.at += int64(n)
			if n > 0 {
				return n, nil
			}
			if err == nil {
				continue
			}
			if err == io.EOF && (r.size < 0 || r.at >= r.size) {
				return 0, io.EOF
			}
			r.body.Close()
			r.body = nil
		}
		if r.tries++; r.tries > 8 {
			return 0, fmt.Errorf("gave up at byte %d of %d: %w", r.at, r.size, err)
		}
		time.Sleep(time.Duration(r.tries) * r.wait)
		if err := r.connect(); err != nil {
			fmt.Println("reconnect:", err)
		}
	}
}

func field(activity []byte, name string) []byte {
	open := []byte("<" + name + ">")
	i := bytes.Index(activity, open)
	if i < 0 {
		return nil
	}
	rest := activity[i+len(open):]
	j := bytes.IndexByte(rest, '<')
	if j < 0 {
		return nil
	}
	return rest[:j]
}

var (
	tflOperator   = []byte("<OperatorRef>TFLO</OperatorRef>")
	activityStart = []byte("<VehicleActivity>")
	activityEnd   = []byte("</VehicleActivity>")
)

type report struct {
	vehicle string
	pos     Position
}

// parseSnapshot returns every London bus in one SIRI-VM file. ok is false when the file is not SIRI-VM
// at all (from 28 July 2026 the archive saved a month of HTML error pages).
func parseSnapshot(xml []byte) (reports []report, ok bool) {
	if !bytes.Contains(xml[:min(len(xml), 2000)], []byte("<Siri")) {
		return nil, false
	}
	for p := 0; ; {
		i := bytes.Index(xml[p:], tflOperator)
		if i < 0 {
			return reports, true
		}
		i += p
		start := bytes.LastIndex(xml[p:i], activityStart)
		end := bytes.Index(xml[i:], activityEnd)
		if end < 0 {
			return reports, true
		}
		if start < 0 {
			p = i + end
			continue
		}
		a := xml[p+start : i+end]
		p = i + end
		t, err1 := time.Parse(time.RFC3339, string(field(a, "RecordedAtTime")))
		lat, err2 := strconv.ParseFloat(string(field(a, "Latitude")), 64)
		lon, err3 := strconv.ParseFloat(string(field(a, "Longitude")), 64)
		dir := map[string]string{"1": "outbound", "2": "inbound"}[string(field(a, "DirectionRef"))]
		vehicle := string(field(a, "VehicleRef"))
		if err1 != nil || err2 != nil || err3 != nil || dir == "" || vehicle == "" {
			continue
		}
		reports = append(reports, report{vehicle, Position{T: t.Unix(), Dir: dir, Lat: lat, Lon: lon,
			Line: string(bytes.ToLower(field(a, "PublishedLineName"))), Trip: string(field(a, "VehicleJourneyRef"))}})
	}
}

// snapshotHour reads the UTC hour out of a name such as 20261217/sirivm-20261217T113902.xml.
func snapshotHour(name string) (int64, bool) {
	i := bytes.LastIndexByte([]byte(name), 'T')
	if i < 8 || len(name) < i+7 {
		return 0, false
	}
	t, err := time.Parse("20060102T150405", name[i-8:i+7])
	return t.Unix() / 3600, err == nil
}

// readDay reads a day's .tar.zst and returns each bus's positions. The archive repeats a bus's last
// report in every file until it makes a new one, so each report is kept once. An archive cut short is an error.
func readDay(src io.Reader) (map[string][]Position, map[int64]*Snapshots, error) {
	z, err := zstd.NewReader(src, zstd.WithDecoderMaxWindow(1<<31), zstd.WithDecoderMaxMemory(4<<30))
	if err != nil {
		return nil, nil, err
	}
	defer z.Close()
	type key struct {
		vehicle string
		t       int64
	}
	type file struct {
		hour int64
		data []byte
	}
	seen := map[key]struct{}{}
	buses := map[string][]Position{}
	hours := map[int64]*Snapshots{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	files := make(chan file, 3)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for f := range files {
				reports, ok := parseSnapshot(f.data)
				mu.Lock()
				h := hours[f.hour]
				if h == nil {
					h = &Snapshots{}
					hours[f.hour] = h
				}
				h.Files++
				if !ok || len(reports) == 0 {
					h.Bad++
				}
				for _, r := range reports {
					k := key{r.vehicle, r.pos.T}
					if _, dup := seen[k]; !dup {
						seen[k] = struct{}{}
						buses[r.vehicle] = append(buses[r.vehicle], r.pos)
					}
				}
				mu.Unlock()
			}
		}()
	}
	t := tar.NewReader(z)
	for {
		var h *tar.Header
		if h, err = t.Next(); err != nil {
			break
		}
		hour, ok := snapshotHour(h.Name)
		if h.Typeflag != tar.TypeReg || !ok {
			continue
		}
		data := make([]byte, h.Size)
		if _, err = io.ReadFull(t, data); err != nil {
			break
		}
		files <- file{hour, data}
	}
	close(files)
	wg.Wait()
	if err != io.EOF {
		return nil, nil, fmt.Errorf("archive cut short: %w", err)
	}
	return buses, hours, nil
}
