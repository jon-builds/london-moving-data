#!/usr/bin/env bash
# Works out every day of one month (YYYY-MM) that is not in backfill/ yet, and saves each as soon as it is done:
# hourly totals are committed to the branch, stop times go to the month's release. Safe to run again.
set -uo pipefail
month=$1 last=2026-12-15   # from 16 December 2026 the live collector has every route
cd "$(dirname "$0")/../.."
branch=$(git rev-parse --abbrev-ref HEAD) tag="bus-stop-times-$month" failed=()
deadline=$((SECONDS + 5 * 3600))   # GitHub stops a job at 6 hours
mkdir -p backfill /tmp/passes
(cd tools/backfill && go build -o /tmp/bf .) || exit 1

day="$month-01"
while [[ $day == "$month"-* && ! $day > $last ]]; do
  if [[ ! -f backfill/$day.json ]]; then
    if ((SECONDS > deadline)); then echo "out of time before $day: run again"; exit 1; fi
    if ! curl -fsI --retry 5 --retry-all-errors -o /dev/null -w '' "https://data.datalibrary.uk/transport/BODS-ARCHIVE/sirivm/sirivm-${day//-/}.tar.zst"; then
      echo "$day: the archive has no file"
    elif /tmp/bf -day "$day" -out backfill -passes /tmp/passes -routes tools/backfill/routes.json; then
      gh release view "$tag" >/dev/null 2>&1 || gh release create "$tag" --target "$branch" --title "Bus stop times, $month" \
        --notes "Every London bus passing every stop, one file a day, worked out from the Bus Open Data archive kept by Open Innovations (https://data.datalibrary.uk/transport/BODS-ARCHIVE/). The columns are explained in the README. Contains public sector information licensed under the Open Government Licence v3.0."
      if gh release upload "$tag" "/tmp/passes/$day.csv.gz" --clobber; then
        git add "backfill/$day.json" && git commit -qm "backfill $day"
        for try in 1 2 3 4 5; do git pull -q --rebase origin "$branch" && git push -q origin "HEAD:$branch" && break; sleep $((try * 5)); done
      else
        rm "backfill/$day.json"; failed+=("$day")
      fi
      rm -f "/tmp/passes/$day.csv.gz"
    else
      failed+=("$day")
    fi
  fi
  day=$(date -ud "$day + 1 day" +%F)
done
git pull -q --rebase origin "$branch" && git push -q origin "HEAD:$branch" || { echo "some days are not pushed"; exit 1; }
if ((${#failed[@]})); then echo "not done: ${failed[*]}"; fi
