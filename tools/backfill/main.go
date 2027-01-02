// Backfill works out one past day's bus speeds from the Bus Open Data archive kept by Open Innovations
// (https://data.datalibrary.uk/transport/BODS-ARCHIVE/). It reads the day as it downloads and never saves the raw file.
//
//	backfill -day 2026-06-10 -out ../../backfill -passes /tmp/passes
package main

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const archive = "https://data.datalibrary.uk/transport/BODS-ARCHIVE/sirivm/sirivm-%s.tar.zst"

type dayFile struct {
	Day           string                       `json:"day"`
	Source        string                       `json:"source"`
	RoutesVersion string                       `json:"routesVersion"`
	Complete      bool                         `json:"complete"`
	Buckets       map[string]map[string]Bucket `json:"buckets"`
	Coverage      map[string][4]int            `json:"coverage"`
	OffRoute      map[string]float64           `json:"offRoute"`
	Unmapped      map[string]int               `json:"unmapped"`
}

func round(v float64, places int) float64 {
	p := math.Pow10(places)
	return math.Round(v*p) / p
}

// summarise keeps the day's own 24 hours: the archive also holds each bus's last report from days before.
func summarise(day time.Time, version string, t *Tally, hours map[int64]*Snapshots) dayFile {
	h0 := day.Unix() / 3600
	inDay := func(h int64) bool { return h >= h0 && h < h0+24 }
	f := dayFile{Day: day.Format("2006-01-02"), Source: "bods-archive-sirivm", RoutesVersion: version, Complete: true,
		Buckets: map[string]map[string]Bucket{}, Coverage: map[string][4]int{}, OffRoute: map[string]float64{}, Unmapped: t.Unmapped}
	for line, lb := range t.Buckets {
		for h, b := range lb {
			if !inDay(h) {
				continue
			}
			if f.Buckets[line] == nil {
				f.Buckets[line] = map[string]Bucket{}
			}
			f.Buckets[line][strconv.FormatInt(h, 10)] = Bucket{math.Round(b[0]), round(b[1], 1), b[2]}
		}
	}
	for h := h0; h < h0+24; h++ {
		s := hours[h]
		if s == nil {
			s = &Snapshots{}
		}
		f.Coverage[strconv.FormatInt(h, 10)] = [4]int{s.Files, s.Files - s.Bad, s.Bad, 0}
		if s.Files-s.Bad < 60 { // half of the usual 120 files an hour
			f.Complete = false
		}
	}
	for line, s := range t.Seen {
		if share := round(float64(s[1])/float64(s[0]), 3); f.Buckets[line] != nil {
			f.OffRoute[line] = share
		}
	}
	return f
}

func writePasses(w io.Writer, passes []Pass, day time.Time) error {
	// One trip after another, route by route: the file is less than half the size it is in time order.
	sort.SliceStable(passes, func(i, j int) bool {
		a, b := passes[i], passes[j]
		return a.Line < b.Line || a.Line == b.Line && (a.Dir < b.Dir || a.Dir == b.Dir && a.Trip < b.Trip)
	})
	gz, _ := gzip.NewWriterLevel(w, gzip.BestCompression)
	b := bufio.NewWriter(gz)
	fmt.Fprintln(b, "t,line,dir,trip,stop")
	for _, p := range passes {
		if p.T >= day.Unix() && p.T < day.Unix()+86400 {
			fmt.Fprintf(b, "%d,%s,%s,%d,%s\n", p.T, p.Line, p.Dir[:1], p.Trip, p.Stop.ID)
		}
	}
	if err := b.Flush(); err != nil {
		return err
	}
	return gz.Close()
}

func run(dayText, out, passDir, routesPath, from string) error {
	started := time.Now()
	day, err := time.Parse("2006-01-02", dayText)
	if err != nil {
		return err
	}
	routes, version, err := loadRoutes(routesPath)
	if err != nil {
		return err
	}
	var src io.Reader
	if from != "" {
		f, err := os.Open(from)
		if err != nil {
			return err
		}
		defer f.Close()
		src = f
	} else if src, err = openURL(fmt.Sprintf(archive, day.Format("20060102"))); err != nil {
		return err
	}
	buses, hours, err := readDay(src)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(buses))
	for v := range buses {
		names = append(names, v)
	}
	sort.Strings(names)
	t, trip := newTally(), 0
	for _, v := range names {
		t.follow(buses[v], routes, &trip)
	}
	f := summarise(day, version, t, hours)
	if len(f.Buckets) == 0 {
		return fmt.Errorf("%s has no usable London buses", dayText)
	}
	if passDir != "" {
		p, err := os.Create(filepath.Join(passDir, dayText+".csv.gz"))
		if err != nil {
			return err
		}
		if err := writePasses(p, t.Passes, day); err != nil {
			return err
		}
		if err := p.Close(); err != nil {
			return err
		}
	}
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	// Written last and in one step, so a file that exists is a day that finished.
	tmp := filepath.Join(out, "."+dayText+".tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(out, dayText+".json")); err != nil {
		return err
	}
	var m, s, n float64
	for _, lb := range f.Buckets {
		for _, b := range lb {
			m, s, n = m+b[0], s+b[1], n+b[2]
		}
	}
	fmt.Printf("%s: %d buses, %d routes, %.2f mph, %.0f km, %.0f hops, complete %v, not in the route data: %s, %s\n", dayText, len(buses),
		len(f.Buckets), m/s*2.23694, m/1000, n, f.Complete, strings.Join(sortedKeys(t.Unmapped), " "), time.Since(started).Round(time.Second))
	return nil
}

func sortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func main() {
	day := flag.String("day", "", "the UTC day to work out, YYYY-MM-DD")
	out := flag.String("out", ".", "folder for the day's hourly totals")
	passes := flag.String("passes", "", "folder for the day's stop times (left out: not written)")
	routes := flag.String("routes", "routes.json", "the route data")
	from := flag.String("from", "", "read this file instead of downloading")
	flag.Parse()
	if err := run(*day, *out, *passes, *routes, *from); err != nil {
		fmt.Fprintln(os.Stderr, *day+":", err)
		os.Exit(1)
	}
}
