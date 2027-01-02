"""Marks the hours in which the archive had files but London's buses had stopped reporting.

    python3 tools/backfill/flag.py

An hour is thin when buses covered less than half the distance they usually do in that hour of that kind of day
(weekday, Saturday or Sunday). Thin hours are listed in each day's file, and the day is not complete. Nothing
is removed: what was timed in a thin hour is still real. Safe to run again.
"""
import collections, datetime, glob, json, os, statistics
from zoneinfo import ZoneInfo

LONDON = ZoneInfo('Europe/London')
folder = os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', '..', 'backfill')
days, usual = {}, collections.defaultdict(list)
for path in sorted(glob.glob(os.path.join(folder, '*.json'))):
    day = days[path] = json.load(open(path))
    metres = collections.Counter()
    for hours in day['buckets'].values():
        for hour, bucket in hours.items():
            metres[hour] += bucket[0]
    day['_hours'] = {}
    for hour, files in day['coverage'].items():
        t = datetime.datetime.fromtimestamp(int(hour) * 3600, LONDON)
        kind = (max(t.weekday() - 4, 0), t.hour)
        day['_hours'][hour] = (kind, metres[hour])
        if files[1] >= 60:
            usual[kind].append(metres[hour])
for path, day in days.items():
    hours = day.pop('_hours')
    day['thin'] = [int(h) for h, (kind, m) in hours.items() if m < statistics.median(usual[kind]) / 2]
    day['complete'] = not day['thin'] and all(files[1] >= 60 for files in day['coverage'].values())
    with open(path, 'w') as f:
        json.dump(day, f, separators=(',', ':'))
print(len(days), 'days,', sum(d['complete'] for d in days.values()), 'complete')
for d in days.values():
    if not d['complete']:
        print(d['day'], [datetime.datetime.fromtimestamp(h * 3600, LONDON).hour for h in d['thin']])
