# london-moving-data

How fast London's buses move, hour by hour. One file a day, written by the London Moving collector, a Cloudflare Worker that reads Transport for London's live bus arrival predictions every 30 seconds and times each bus from stop to stop.

The data starts on the day the collector went live and covers 12 bus routes: 9, 11, 12, 15, 24, 38, 73, 88, 139, 159, 390 and 453.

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

## Source and licence

Powered by TfL Open Data. Contains OS data © Crown copyright and database rights 2016.

The figures are derived from Transport for London's Unified API and are shared under the same terms TfL publishes its data on ([Transport Data Service terms](https://tfl.gov.uk/corporate/terms-and-conditions/transport-data-service), based on the Open Government Licence v2.0). This is an independent project, not endorsed by or affiliated with Transport for London.
