package main

import (
	"encoding/json"
	"math"
	"os"
	"sort"
)

const (
	earth       = 6371000.0
	nearRoute   = 60.0    // metres: further from the route's line than this is off the route
	pastStop    = 20.0    // metres beyond a stop at which a bus counts as having passed it
	maxBack     = 150.0   // metres a bus may seem to go backwards (GPS jitter) before it is off the route
	tripGap     = 10 * 60 // seconds unseen before timing starts again
	offRouteGap = 2 * 60  // seconds off the route (a diversion, or a route since changed) before timing starts again
	// The same limits as the live collector (london-moving, src/core.ts).
	maxSpeed = 20.0    // m/s: faster than this between stops is a data glitch
	maxHop   = 20 * 60 // seconds: a longer stop-to-stop hop is a bus held or out of service
)

type point struct{ x, y, d float64 }

type Stop struct {
	ID string
	D  float64
}

type Route struct {
	shape []point
	stops []Stop
}

// Bucket is [metres, seconds, hops], as in hourly/.
type Bucket [3]float64

// Pass is one bus passing one stop. Trip numbers are ours and mean nothing outside the day.
type Pass struct {
	T         int64
	Line, Dir string
	Trip      int
	Stop      Stop
}

func project(lat, lon float64) (x, y float64) {
	return lon * math.Pi / 180 * earth * math.Cos(51.5*math.Pi/180), lat * math.Pi / 180 * earth
}

func newRoute(length float64, stops []Stop, shape [][2]float64) *Route {
	r := &Route{stops: stops}
	d := 0.0
	for i, p := range shape {
		x, y := project(p[0], p[1])
		if i > 0 {
			d += math.Hypot(x-r.shape[i-1].x, y-r.shape[i-1].y)
		}
		r.shape = append(r.shape, point{x, y, d})
	}
	// The shape is simplified, so it is a little short: stretch it to the length the stops were measured on.
	for i := range r.shape {
		r.shape[i].d *= length / d
	}
	return r
}

func loadRoutes(path string) (map[string]*Route, string, error) {
	var file struct {
		V      string
		Routes map[string]struct {
			Len   float64
			Stops [][2]any
			Shape [][2]float64
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, "", err
	}
	routes := map[string]*Route{}
	for k, r := range file.Routes {
		stops := make([]Stop, len(r.Stops))
		for i, s := range r.Stops {
			stops[i] = Stop{s[0].(string), s[1].(float64)}
		}
		routes[k] = newRoute(r.Len, stops, r.Shape)
	}
	return routes, file.V, nil
}

// locate finds how far along the route a position is, looking only between from and to.
func (r *Route) locate(x, y, from, to float64) (along float64, ok bool) {
	best := nearRoute + 1
	for i := 1; i < len(r.shape); i++ {
		a, b := r.shape[i-1], r.shape[i]
		if b.d < from || a.d > to {
			continue
		}
		dx, dy := b.x-a.x, b.y-a.y
		t := 0.0
		if l := dx*dx + dy*dy; l > 0 {
			t = max(0, min(1, ((x-a.x)*dx+(y-a.y)*dy)/l))
		}
		d := a.d + t*(b.d-a.d)
		if d < from || d > to {
			continue
		}
		if off := math.Hypot(x-a.x-t*dx, y-a.y-t*dy); off < best-0.5 {
			best, along = off, d
		}
	}
	return along, best <= nearRoute
}

// Tally is what one or more buses add up to.
type Tally struct {
	Buckets  map[string]map[int64]*Bucket
	Passes   []Pass
	Rejected int
	Seen     map[string]*[2]int // per line: positions, and how many were off the route
	Unmapped map[string]int     // positions on routes that are not in the route data
}

func newTally() *Tally {
	return &Tally{Buckets: map[string]map[int64]*Bucket{}, Seen: map[string]*[2]int{}, Unmapped: map[string]int{}}
}

// follow times one bus from stop to stop. A hop runs from one passed stop to the next, so time at stops and in
// traffic counts, and waiting before the first stop and after the last does not.
func (y *Tally) follow(ps []Position, routes map[string]*Route, trip *int) {
	sort.Slice(ps, func(i, j int) bool { return ps[i].T < ps[j].T })
	var (
		on      bool
		cur     *Route
		tripRef string
		seenAt  int64
		along   float64
		next    int
		hasPass bool
		passD   float64
		passT   float64
	)
	for _, p := range ps {
		r := routes[p.Line+"|"+p.Dir]
		if r == nil {
			y.Unmapped[p.Line]++
			on = false
			continue
		}
		seen := y.Seen[p.Line]
		if seen == nil {
			seen = &[2]int{}
			y.Seen[p.Line] = seen
		}
		seen[0]++
		if r != cur || p.Trip != tripRef || p.T-seenAt > tripGap {
			on = false
		}
		cur, tripRef = r, p.Trip
		px, py := project(p.Lat, p.Lon)
		from, to := math.Inf(-1), math.Inf(1)
		if on {
			from, to = along-maxBack, along+25*float64(p.T-seenAt)+200
		}
		d, ok := r.locate(px, py, from, to)
		if !ok {
			seen[1]++
			if p.T-seenAt > offRouteGap {
				on = false
			}
			continue
		}
		if !on {
			on, along, seenAt, hasPass, next = true, d, p.T, false, 0
			for next < len(r.stops) && r.stops[next].D+pastStop <= along {
				next++
			}
			*trip++
			continue
		}
		if d > along {
			// The last stop is never passed: the trip ends there.
			for ; next < len(r.stops)-1 && r.stops[next].D+pastStop <= d; next++ {
				stop := r.stops[next]
				t := float64(seenAt) + (stop.D+pastStop-along)/(d-along)*float64(p.T-seenAt)
				y.Passes = append(y.Passes, Pass{int64(t), p.Line, p.Dir, *trip, stop})
				if hasPass {
					m, s := stop.D-passD, t-passT
					if m > 0 && s > 0 && m/s <= maxSpeed && s <= maxHop {
						y.add(p.Line, int64(t)/3600, m, s)
					} else {
						y.Rejected++
					}
				}
				hasPass, passD, passT = true, stop.D, t
			}
			along = d
		}
		seenAt = p.T
	}
}

func (y *Tally) add(line string, hour int64, metres, seconds float64) {
	hours := y.Buckets[line]
	if hours == nil {
		hours = map[int64]*Bucket{}
		y.Buckets[line] = hours
	}
	b := hours[hour]
	if b == nil {
		b = &Bucket{}
		hours[hour] = b
	}
	b[0] += metres
	b[1] += seconds
	b[2]++
}
