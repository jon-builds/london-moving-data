# london-moving-data

How fast London's buses move, hour by hour. One file a day, written by the London Moving collector, a Cloudflare Worker that reads Transport for London's live bus arrival predictions every 30 seconds and times each bus from stop to stop.

The collector's data starts on 14 December 2026 with 12 bus routes (9, 11, 12, 15, 24, 38, 73, 88, 139, 159, 390 and 453) and covers every bus route from 16 December 2026.

Days before that, back to 1 January 2026, are in `backfill/`. They are worked out from a different source: the [Bus Open Data archive](https://data.datalibrary.uk/transport/BODS-ARCHIVE/) kept by [Open Innovations](https://open-innovations.org/). Thank you to them for collecting it and sharing it freely.

## Files

`hourly/YYYY-MM-DD.json`, one per UTC day, added about 15 minutes after the day ends:

```json
{
  "day": "2026-12-15",
  "routesVersion": "…",
  "complete": true,
  "buckets": { "24": { "<hour>": [metres, seconds, hops] } },
  "coverage": { "<hour>": [polls, fresh, failed, limited] }
}
```

- `<hour>` is hours since 1970-01-01 00:00 UTC (multiply by 3,600,000 for a Unix time in ms).
- `buckets[route][hour]` = distance travelled in metres, time taken in seconds, and the number of stop-to-stop hops timed in that hour. Average speed = metres / seconds.
- `coverage[hour]` = how many times the collector polled TfL that hour, how many of those returned new data, how many failed, and how many TfL rate-limited. An hour with few fresh polls has less data behind it.
- `complete` is false when the file was written so late that the collector had already dropped some of that day's hours from memory (it keeps about a week). Hours the collector was not running simply have no entry, so check `coverage` for gaps.
- `routesVersion` names the version of the stop-distance table the hops were measured against.

## Backfill: 1 January to 15 December 2026

`backfill/YYYY-MM-DD.json`, one per UTC day, has the same `buckets` as `hourly/`. The differences:

- **Source.** The archive saved where every bus said it was, about every 30 seconds. Each bus is placed on its route's line, and timed from one stop to the next. The limits on what counts as a real hop are the same as the live collector's. On 17 December 2026, which both sources recorded, London's average came out at 8.76 mph here and 8.79 mph in `hourly/`; 95% of routes were within 5% of each other.
- `source` is `bods-archive-sirivm`.
- `coverage[hour]` = files the archive has for that hour (120 is a full hour), how many had London buses in them, how many did not, and 0.
- `thin` lists the hours in which London's buses covered less than half their usual distance, because the archive was down or the buses had stopped reporting (often around 2 AM). What was timed in a thin hour is real, but there is little of it.
- `complete` is false when a day has a thin hour, or an hour with fewer than 60 usable files. 224 of the 263 days are complete, and most of the others lack only an hour or two.
- `offRoute[route]` = the share of that route's positions that were more than 60 m from the route as it ran in December 2026. A high share means the route has changed since, or was on diversion: only the part it shares with December's route is timed.
- `unmapped` = positions on routes that were gone by December 2026, which are not timed. The main ones are the 326, 349, 472 and 533.

**Missing days.** 86 days have no file: 16-27 February, 2-3 July, 29 July-26 August (the archive was down or saved error pages) and 3 November-15 December (it did not collect this feed). Only part of the day is there for 10-12 January, 30 January, 15 and 28 February, 20-21 April, 4, 5 and 28 July, 27 August, 31 October and 1-2 November. Gaps are not filled with guesses.

**Stop times.** Every bus passing every stop is in this repository's [releases](https://github.com/jon-builds/london-moving-data/releases), one `YYYY-MM-DD.csv.gz` per day: `t` (Unix seconds), `line`, `dir` (`i` inbound, `o` outbound), `trip` (a number that only has meaning within the day) and `stop` (TfL's stop id). `t` is when the bus was 20 m past the stop, estimated between two reports of its position.

The code is in `tools/backfill/`. To work out a day yourself: `cd tools/backfill && go run . -day 2026-06-10`.

## Source and licence

`hourly/`:

Powered by TfL Open Data. Contains OS data © Crown copyright and database rights 2016.

The figures are derived from Transport for London's Unified API and are shared under the same terms TfL publishes its data on ([Transport Data Service terms](https://tfl.gov.uk/corporate/terms-and-conditions/transport-data-service), based on the Open Government Licence v2.0). This is an independent project, not endorsed by or affiliated with Transport for London.

`backfill/` and the stop times: derived from the UK Government's [Bus Open Data Service](https://www.bus-data.dft.gov.uk/), as archived by [Open Innovations](https://open-innovations.org/) in the [Bus Open Data archive](https://data.datalibrary.uk/transport/BODS-ARCHIVE/). Contains public sector information licensed under the [Open Government Licence v3.0](https://www.nationalarchives.gov.uk/doc/open-government-licence/version/3/). Route lines and stop distances come from TfL Open Data, as above.
