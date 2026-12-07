"""Align UTC Telegram timestamps to closed Binance Spot BTCUSDT one-second bars."""
import argparse
import csv
import os
import tempfile
import time
from datetime import datetime
from decimal import Decimal
from pathlib import Path

import requests

BASE = 'https://data-api.binance.vision/api/v3/'
COLS = {'btc_usdt_at_publish': 0, 'btc_usdt_after_5m': 300, 'btc_usdt_after_15m': 900}


def get(session, path, **params):
    for attempt in range(5):
        try:
            r = session.get(BASE + path, params=params, timeout=18)
            if r.status_code == 429 and attempt < 4:
                time.sleep(max(1, int(r.headers.get('Retry-After', '5'))))
                continue
            r.raise_for_status()
            return r.json()
        except requests.RequestException:
            if attempt == 4 or ('r' in locals() and r.status_code == 418):
                raise
            time.sleep(2 ** attempt)


def load_prices(session, targets, prices):
    # A price for timestamp t is the close of [t-1s, t), never a later trade.
    need = sorted(targets - prices.keys())
    i = 0
    while i < len(need):
        start = i
        while i < len(need) and need[i] - need[start] < 1000:
            i += 1
        group = set(need[start:i]); lo, hi = need[start]-1, need[i-1]-1
        candles = get(session, 'klines', symbol='BTCUSDT', interval='1s',
                      startTime=1000*lo, endTime=1000*hi+999, limit=hi-lo+1)
        for k in candles:
            t = k[0] // 1000 + 1
            if t in group and k[0] == 1000*(t-1) and k[6] == 1000*t-1 and Decimal(k[4]) > 0:
                prices[t] = k[4]
        if not group.issubset(prices):
            raise RuntimeError(f'Missing closed 1s bar at {min(group - prices.keys())}; no substitution made')


def save(out, fields, rows, ts, prices):
    with tempfile.NamedTemporaryFile(mode='w', encoding='utf-8', newline='', dir=out.parent,
                                     delete=False) as f:
        try:
            w = csv.DictWriter(f, fieldnames=fields + list(COLS)); w.writeheader()
            for row, t in zip(rows, ts):
                w.writerow({**row, **{col: prices.get(t+dt, '') for col, dt in COLS.items()}})
            f.flush(); os.fsync(f.fileno()); f.close(); os.replace(f.name, out)
        finally:
            Path(f.name).unlink(missing_ok=True)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('source', type=Path); p.add_argument('output', type=Path)
    p.add_argument('--wait', action='store_true', help='update the same output until all target times have elapsed')
    a = p.parse_args()
    if a.source.resolve() == a.output.resolve():
        p.error('output must differ from the original news CSV')
    with a.source.open(encoding='utf-8-sig', newline='') as f:
        r = csv.DictReader(f); fields = r.fieldnames; rows = list(r)
    ts = [int(datetime.strptime(x['published_at_utc'], '%Y-%m-%dT%H:%M:%S%z').timestamp()) for x in rows]
    targets = {t+dt for t in ts for dt in COLS.values()}; prices = {}
    with requests.Session() as s:
        while True:
            # Two-second publication buffer; only fully closed bars are eligible.
            now = get(s, 'time')['serverTime'] // 1000 - 2
            load_prices(s, {t for t in targets if t <= now}, prices)
            save(a.output, fields, rows, ts, prices)
            pending = sorted(targets - prices.keys())
            print('filled / total:', {col: (sum(t+dt in prices for t in ts), len(ts)) for col, dt in COLS.items()}, flush=True)
            if not pending or not a.wait:
                return
            time.sleep(max(1, pending[0] - now + 1))


if __name__ == '__main__':
    main()
