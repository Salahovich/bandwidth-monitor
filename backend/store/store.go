package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite"

	"github.com/msalah/bandwidth-monitor/router"
)

type Store struct {
	db *sql.DB
}

type Sample struct {
	TS         time.Time
	ConnDomain string
	RxCounter  uint64
	TxCounter  uint64
	RxPackets  uint64
	TxPackets  uint64
}

type Usage struct {
	RxBytes uint64
	TxBytes uint64
	From    time.Time
	To      time.Time
}

type Bucket struct {
	BucketStart time.Time
	RxBytes     uint64
	TxBytes     uint64
}

// counter32Max is 2^32; Huawei's WANStats are 32-bit unsigned counters.
const counter32Max = uint64(1) << 32

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS samples (
  ts           INTEGER NOT NULL,
  conn_domain  TEXT    NOT NULL,
  rx_counter   INTEGER NOT NULL,
  tx_counter   INTEGER NOT NULL,
  rx_packets   INTEGER NOT NULL,
  tx_packets   INTEGER NOT NULL,
  PRIMARY KEY (ts, conn_domain)
);
CREATE INDEX IF NOT EXISTS idx_samples_ts ON samples(ts);
`)
	return err
}

func (s *Store) Insert(snap *router.Snapshot) error {
	_, err := s.db.Exec(
		`INSERT OR REPLACE INTO samples(ts, conn_domain, rx_counter, tx_counter, rx_packets, tx_packets) VALUES (?,?,?,?,?,?)`,
		snap.Timestamp.Unix(), snap.ConnDomain, snap.RxBytes, snap.TxBytes, snap.RxPackets, snap.TxPackets,
	)
	return err
}

// Latest returns the most recent sample for the active (highest-counter) connection,
// or sql.ErrNoRows if the table is empty.
func (s *Store) Latest() (*Sample, error) {
	row := s.db.QueryRow(`SELECT ts, conn_domain, rx_counter, tx_counter, rx_packets, tx_packets
		FROM samples ORDER BY ts DESC LIMIT 1`)
	return scanSample(row)
}

// ActiveConnDomain returns the connection that has accumulated the most traffic,
// which we treat as the user's primary internet WAN.
func (s *Store) ActiveConnDomain() (string, error) {
	row := s.db.QueryRow(`SELECT conn_domain FROM samples
		ORDER BY (rx_counter + tx_counter) DESC LIMIT 1`)
	var d string
	if err := row.Scan(&d); err != nil {
		return "", err
	}
	return d, nil
}

// UsageBetween walks samples in order and sums wrap-aware deltas. The boundary
// rule: include any sample whose timestamp is strictly < `to`. The first sample
// of the window is the anchor (delta=0 from it); deltas accumulate from there.
// If there is a sample just before `from`, we use it as the anchor instead so
// we don't lose the partial bucket that straddles the boundary.
func (s *Store) UsageBetween(from, to time.Time) (*Usage, error) {
	if !from.Before(to) {
		return nil, errors.New("from must be before to")
	}
	conn, err := s.ActiveConnDomain()
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return &Usage{From: from, To: to}, nil
		}
		return nil, err
	}

	// Anchor: last sample at-or-before `from` (if any), else earliest in window.
	var anchor *Sample
	row := s.db.QueryRow(`SELECT ts, conn_domain, rx_counter, tx_counter, rx_packets, tx_packets
		FROM samples WHERE conn_domain = ? AND ts <= ? ORDER BY ts DESC LIMIT 1`, conn, from.Unix())
	if a, err := scanSample(row); err == nil {
		anchor = a
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	rows, err := s.db.Query(`SELECT ts, conn_domain, rx_counter, tx_counter, rx_packets, tx_packets
		FROM samples WHERE conn_domain = ? AND ts > ? AND ts < ? ORDER BY ts ASC`,
		conn, func() int64 {
			if anchor != nil {
				return anchor.TS.Unix()
			}
			return from.Unix() - 1
		}(),
		to.Unix(),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	u := &Usage{From: from, To: to}
	prev := anchor
	for rows.Next() {
		curr, err := scanSampleRows(rows)
		if err != nil {
			return nil, err
		}
		if prev != nil {
			rxD := wrapDelta(prev.RxCounter, curr.RxCounter)
			txD := wrapDelta(prev.TxCounter, curr.TxCounter)
			// Only count the portion that falls within [from, to). If the
			// straddle is partial, prorate by time.
			rxD, txD = proratedToWindow(prev.TS, curr.TS, from, to, rxD, txD)
			u.RxBytes += rxD
			u.TxBytes += txD
		}
		prev = curr
	}
	return u, rows.Err()
}

// Series buckets samples into fixed-width windows aligned to UTC. bucketSeconds
// is typically 3600 (hour) or 86400 (day).
func (s *Store) Series(from, to time.Time, bucketSeconds int) ([]Bucket, error) {
	if bucketSeconds <= 0 {
		return nil, errors.New("bucketSeconds must be > 0")
	}
	conn, err := s.ActiveConnDomain()
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}

	rows, err := s.db.Query(`SELECT ts, conn_domain, rx_counter, tx_counter, rx_packets, tx_packets
		FROM samples WHERE conn_domain = ? AND ts >= ? AND ts < ? ORDER BY ts ASC`,
		conn, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	bucketMap := map[int64]*Bucket{}
	var prev *Sample
	for rows.Next() {
		curr, err := scanSampleRows(rows)
		if err != nil {
			return nil, err
		}
		if prev != nil {
			rxD := wrapDelta(prev.RxCounter, curr.RxCounter)
			txD := wrapDelta(prev.TxCounter, curr.TxCounter)
			// Attribute the delta to the bucket containing `curr` (simpler than
			// pro-rating across bucket boundaries; bucket size is much larger
			// than poll interval so error is negligible).
			bucketKey := (curr.TS.Unix() / int64(bucketSeconds)) * int64(bucketSeconds)
			b := bucketMap[bucketKey]
			if b == nil {
				b = &Bucket{BucketStart: time.Unix(bucketKey, 0).UTC()}
				bucketMap[bucketKey] = b
			}
			b.RxBytes += rxD
			b.TxBytes += txD
		}
		prev = curr
	}

	// Emit buckets in chronological order.
	startKey := (from.Unix() / int64(bucketSeconds)) * int64(bucketSeconds)
	endKey := to.Unix()
	out := []Bucket{}
	for k := startKey; k < endKey; k += int64(bucketSeconds) {
		if b, ok := bucketMap[k]; ok {
			out = append(out, *b)
		} else {
			out = append(out, Bucket{BucketStart: time.Unix(k, 0).UTC()})
		}
	}
	return out, rows.Err()
}

// wrapDelta computes the unsigned delta from prev to curr, treating a decrease
// as a 32-bit counter wrap. A router reboot is also a decrease; in that case
// this over-counts by up to ~4 GiB once. We accept that for v1.
func wrapDelta(prev, curr uint64) uint64 {
	if curr >= prev {
		return curr - prev
	}
	return counter32Max - prev + curr
}

// proratedToWindow trims a delta accumulated between two sample timestamps to
// the portion that falls within [from, to). If the two samples bracket the
// boundary, we linearly prorate.
func proratedToWindow(prevTS, currTS, from, to time.Time, rxD, txD uint64) (uint64, uint64) {
	if !currTS.After(from) || !prevTS.Before(to) {
		return 0, 0
	}
	if !prevTS.Before(from) && !currTS.After(to) {
		return rxD, txD
	}
	span := currTS.Sub(prevTS).Seconds()
	if span <= 0 {
		return 0, 0
	}
	lo := prevTS
	if from.After(lo) {
		lo = from
	}
	hi := currTS
	if to.Before(hi) {
		hi = to
	}
	frac := hi.Sub(lo).Seconds() / span
	if frac <= 0 {
		return 0, 0
	}
	if frac >= 1 {
		return rxD, txD
	}
	return uint64(float64(rxD) * frac), uint64(float64(txD) * frac)
}

func scanSample(row *sql.Row) (*Sample, error) {
	var ts int64
	var s Sample
	if err := row.Scan(&ts, &s.ConnDomain, &s.RxCounter, &s.TxCounter, &s.RxPackets, &s.TxPackets); err != nil {
		return nil, err
	}
	s.TS = time.Unix(ts, 0)
	return &s, nil
}

func scanSampleRows(rows *sql.Rows) (*Sample, error) {
	var ts int64
	var s Sample
	if err := rows.Scan(&ts, &s.ConnDomain, &s.RxCounter, &s.TxCounter, &s.RxPackets, &s.TxPackets); err != nil {
		return nil, err
	}
	s.TS = time.Unix(ts, 0)
	return &s, nil
}
