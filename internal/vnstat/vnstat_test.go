package vnstat

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/wade6716/vnstat-reporter/internal/billing"
)

const gib int64 = 1024 * 1024 * 1024

func intPtr(v int) *int { return &v }

func TestVnstatV2SameTimezone(t *testing.T) {
	payload := Payload{
		JSONVersion: "2",
		Interfaces: []InterfacePayload{
			{
				Name: "eth0",
				Traffic: &TrafficPayload{
					Day: []DayEntry{
						{Date: &DatePayload{Year: intPtr(2026), Month: intPtr(11), Day: intPtr(21)}, Rx: 1 * gib, Tx: 2 * gib},
						{Date: &DatePayload{Year: intPtr(2026), Month: intPtr(11), Day: intPtr(22)}, Rx: 3 * gib, Tx: 4 * gib},
						{Date: &DatePayload{Year: intPtr(2026), Month: intPtr(11), Day: intPtr(23)}, Rx: 5 * gib, Tx: 6 * gib},
					},
				},
			},
		},
	}

	res, err := AggregateInterfaceTraffic(
		payload,
		"eth0",
		billing.NewDate(2026, time.November, 22),
		billing.NewDate(2026, time.November, 23),
		time.UTC,
		time.UTC,
		time.Time{},
	)
	if err != nil {
		t.Fatalf("AggregateInterfaceTraffic failed: %v", err)
	}
	if res.TimezonePrecision != "exact" {
		t.Errorf("precision = %q, want exact", res.TimezonePrecision)
	}
	wantTotal := TrafficBytes{Rx: 8 * gib, Tx: 10 * gib}
	if res.CycleTotal != wantTotal {
		t.Errorf("CycleTotal = %+v, want %+v", res.CycleTotal, wantTotal)
	}
	if len(res.DailyRecords) != 2 {
		t.Errorf("len(DailyRecords) = %d, want 2", len(res.DailyRecords))
	}
}

func TestVnstatV1KiBMultiplier(t *testing.T) {
	raw := `{"jsonversion":"1","interfaces":[{"id":"eth0","traffic":{"days":[{"date":{"year":2026,"month":12,"day":1},"rx":1024,"tx":2048}]}}]}`
	var payload Payload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	res, err := AggregateInterfaceTraffic(
		payload,
		"eth0",
		billing.NewDate(2026, time.December, 1),
		billing.NewDate(2026, time.December, 1),
		time.UTC,
		time.UTC,
		time.Time{},
	)
	if err != nil {
		t.Fatalf("AggregateInterfaceTraffic failed: %v", err)
	}
	want := TrafficBytes{Rx: 1024 * 1024, Tx: 2048 * 1024}
	if res.CycleTotal != want {
		t.Errorf("CycleTotal = %+v, want %+v", res.CycleTotal, want)
	}
}

func TestCrossTimezoneHourlyExactOnResetDay(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}

	payload := Payload{
		JSONVersion: "2",
		Interfaces: []InterfacePayload{
			{
				Name: "eth0",
				Traffic: &TrafficPayload{
					Day: []DayEntry{
						{Date: &DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(21)}, Rx: 10 * gib, Tx: 10 * gib},
					},
					Hour: []HourEntry{
						{Date: &DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(21)}, Time: &TimePayload{Hour: intPtr(15), Minute: intPtr(0)}, Rx: 7 * gib, Tx: 7 * gib},
						{Date: &DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(21)}, Time: &TimePayload{Hour: intPtr(16), Minute: intPtr(0)}, Rx: 1 * gib, Tx: 2 * gib},
						{Date: &DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(21)}, Time: &TimePayload{Hour: intPtr(17), Minute: intPtr(0)}, Rx: 2 * gib, Tx: 1 * gib},
					},
				},
			},
		},
	}

	nowUTC := time.Date(2026, time.December, 21, 17, 30, 0, 0, time.UTC)
	res, err := AggregateInterfaceTraffic(
		payload,
		"eth0",
		billing.NewDate(2026, time.December, 22),
		billing.NewDate(2026, time.December, 22),
		shanghai,
		time.UTC,
		nowUTC,
	)
	if err != nil {
		t.Fatalf("AggregateInterfaceTraffic failed: %v", err)
	}
	if res.TimezonePrecision != "hourly_exact" {
		t.Errorf("precision = %q, want hourly_exact", res.TimezonePrecision)
	}
	want := TrafficBytes{Rx: 3 * gib, Tx: 3 * gib}
	if res.CycleTotal != want {
		t.Errorf("CycleTotal = %+v, want %+v", res.CycleTotal, want)
	}
	if res.DailyRecords[billing.NewDate(2026, time.December, 22)] != want {
		t.Errorf("daily record Dec 22 = %+v, want %+v", res.DailyRecords[billing.NewDate(2026, time.December, 22)], want)
	}
}

func TestCrossTimezoneFallbackWithExactSingleDay(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}

	var hours []HourEntry
	for _, day := range []int{20, 21} {
		for h := 0; h < 24; h++ {
			d, hr := day, h
			hours = append(hours, HourEntry{
				Date: &DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: &d},
				Time: &TimePayload{Hour: &hr, Minute: intPtr(0)},
				Rx:   100,
				Tx:   200,
			})
		}
	}

	payload := Payload{
		JSONVersion: "2",
		Interfaces: []InterfacePayload{
			{
				Name: "eth0",
				Traffic: &TrafficPayload{
					Day: []DayEntry{
						{Date: &DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(10)}, Rx: 1000, Tx: 2000},
						{Date: &DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(21)}, Rx: 2400, Tx: 4800},
					},
					Hour: hours,
				},
			},
		},
	}

	nowUTC := time.Date(2026, time.December, 21, 18, 30, 0, 0, time.UTC)
	res, err := AggregateInterfaceTraffic(
		payload,
		"eth0",
		billing.NewDate(2026, time.December, 10),
		billing.NewDate(2026, time.December, 22),
		shanghai,
		time.UTC,
		nowUTC,
	)
	if err != nil {
		t.Fatalf("AggregateInterfaceTraffic failed: %v", err)
	}
	if res.TimezonePrecision != "daily_approx" {
		t.Errorf("precision = %q, want daily_approx", res.TimezonePrecision)
	}
	if res.CycleTotal != (TrafficBytes{Rx: 3400, Tx: 6800}) {
		t.Errorf("CycleTotal = %+v, want {3400 6800}", res.CycleTotal)
	}
	if _, ok := res.ExactSingleDays[billing.NewDate(2026, time.December, 22)]; !ok {
		t.Errorf("expected Dec 22 in ExactSingleDays")
	}
	got21, ok := res.ExactSingleDays[billing.NewDate(2026, time.December, 21)]
	if !ok {
		t.Fatalf("expected Dec 21 in ExactSingleDays")
	}
	if got21 != (TrafficBytes{Rx: 2400, Tx: 4800}) {
		t.Errorf("ExactSingleDays Dec 21 = %+v, want {2400 4800}", got21)
	}
}

func TestEmptyInterfacesReturnsVnstatError(t *testing.T) {
	_, err := AggregateInterfaceTraffic(
		Payload{JSONVersion: "2", Interfaces: nil},
		"eth0",
		billing.NewDate(2026, time.December, 1),
		billing.NewDate(2026, time.December, 1),
		time.UTC,
		time.UTC,
		time.Time{},
	)
	var vErr *VnstatError
	if !errors.As(err, &vErr) {
		t.Fatalf("expected *VnstatError, got %v", err)
	}
}

func TestExtractInterfaceSeriesFiveMinuteAndV1Hours(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}

	rawV2 := `{
		"jsonversion": "2",
		"interfaces": [{
			"name": "eth0",
			"traffic": {
				"fiveminute": [
					{"date":{"year":2026,"month":12,"day":7},"time":{"hour":14,"minute":10},"rx":200,"tx":300},
					{"date":{"year":2026,"month":12,"day":7},"time":{"hour":14,"minute":5},"rx":100,"tx":150},
					{"date":{"year":2026,"month":12,"day":7},"time":{"hour":14,"minute":5},"rx":50,"tx":50}
				],
				"hour": [
					{"date":{"year":2026,"month":12,"day":7},"time":{"hour":14,"minute":0},"rx":1000,"tx":2000}
				]
			}
		}]
	}`
	var p2 Payload
	if err := json.Unmarshal([]byte(rawV2), &p2); err != nil {
		t.Fatalf("unmarshal v2: %v", err)
	}
	s2, err := ExtractInterfaceSeries(p2, "eth0", shanghai)
	if err != nil {
		t.Fatalf("ExtractInterfaceSeries v2: %v", err)
	}
	if len(s2.FiveMinute) != 2 {
		t.Fatalf("len(FiveMinute) = %d, want 2", len(s2.FiveMinute))
	}
	// Sorted ascending and merged duplicate 14:05 CST (06:05 UTC)
	wantFirstTime := time.Date(2026, time.December, 7, 6, 5, 0, 0, time.UTC)
	if !s2.FiveMinute[0].StartUTC.Equal(wantFirstTime) {
		t.Errorf("first bucket time = %s, want %s", s2.FiveMinute[0].StartUTC, wantFirstTime)
	}
	if s2.FiveMinute[0].Traffic != (TrafficBytes{Rx: 150, Tx: 200}) {
		t.Errorf("merged 14:05 traffic = %+v, want {150 200}", s2.FiveMinute[0].Traffic)
	}
	if len(s2.Hourly) != 1 || s2.Hourly[0].Traffic != (TrafficBytes{Rx: 1000, Tx: 2000}) {
		t.Errorf("hourly buckets = %+v", s2.Hourly)
	}

	// v1 JSON with "hours" in KiB
	rawV1 := `{"jsonversion":"1","interfaces":[{"id":"eth0","traffic":{"hours":[{"date":{"year":2026,"month":12,"day":7},"time":{"hour":10,"minute":0},"rx":10,"tx":20}]}}]}`
	var p1 Payload
	if err := json.Unmarshal([]byte(rawV1), &p1); err != nil {
		t.Fatalf("unmarshal v1: %v", err)
	}
	s1, err := ExtractInterfaceSeries(p1, "eth0", time.UTC)
	if err != nil {
		t.Fatalf("ExtractInterfaceSeries v1: %v", err)
	}
	if len(s1.FiveMinute) != 0 {
		t.Errorf("v1 FiveMinute = %d, want 0", len(s1.FiveMinute))
	}
	if len(s1.Hourly) != 1 || s1.Hourly[0].Traffic != (TrafficBytes{Rx: 10 * 1024, Tx: 20 * 1024}) {
		t.Errorf("v1 Hourly = %+v", s1.Hourly)
	}
}

func TestCrossThreeTimezonesDecoupledCycleAndDaily(t *testing.T) {
	toronto, err := time.LoadLocation("America/Toronto")
	if err != nil {
		t.Fatalf("load America/Toronto: %v", err)
	}
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}

	// Build hourly entries in vnstatTZ=UTC from 2026-12-21 16:00 UTC through 2026-12-23 00:00 UTC.
	// - [Dec 21 16:00, Dec 22 05:00) (13h): Beijing Dec 22 00..12, Toronto Dec 21 11..23 (OLD cycle) -> 1 GiB/h
	// - [Dec 22 05:00, Dec 22 16:00) (11h): Beijing Dec 22 13..23, Toronto Dec 22 00..10 (NEW cycle) -> 2 GiB/h
	// - [Dec 22 16:00, Dec 23 00:00) ( 8h): Beijing Dec 23 00..07, Toronto Dec 22 11..18 (NEW cycle) -> 3 GiB/h
	// -  Dec 23 00:00 (at nowUTC): future/starting hour -> 100 GiB (must be excluded)
	var hours []HourEntry
	start := time.Date(2026, time.December, 21, 16, 0, 0, 0, time.UTC)
	torontoResetUTC := time.Date(2026, time.December, 22, 5, 0, 0, 0, time.UTC)
	beijingDec23UTC := time.Date(2026, time.December, 22, 16, 0, 0, 0, time.UTC)
	nowUTC := time.Date(2026, time.December, 23, 0, 0, 0, 0, time.UTC)

	for ts := start; !ts.After(nowUTC); ts = ts.Add(time.Hour) {
		y, m, d := ts.Year(), int(ts.Month()), ts.Day()
		hr := ts.Hour()
		var rx int64
		switch {
		case !ts.Before(nowUTC):
			rx = 100 * gib
		case !ts.Before(beijingDec23UTC):
			rx = 3 * gib
		case !ts.Before(torontoResetUTC):
			rx = 2 * gib
		default:
			rx = 1 * gib
		}
		hours = append(hours, HourEntry{
			Date: &DatePayload{Year: &y, Month: &m, Day: &d},
			Time: &TimePayload{Hour: &hr, Minute: intPtr(0)},
			Rx:   rx,
			Tx:   0,
		})
	}

	payload := Payload{
		JSONVersion: "2",
		Interfaces: []InterfacePayload{
			{
				Name: "eth0",
				Traffic: &TrafficPayload{
					Day: []DayEntry{
						{Date: &DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(21)}, Rx: 999 * gib},
						{Date: &DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(22)}, Rx: 999 * gib},
					},
					Hour: hours,
				},
			},
		},
	}

	res, err := AggregateInterfaceTrafficWithOptions(payload, "eth0", AggregateOptions{
		CycleStart:           billing.NewDate(2026, time.December, 22),
		CycleEnd:             billing.NewDate(2026, time.December, 22),
		CycleEndExclusiveUTC: nowUTC,
		ResetTZ:              toronto,
		ReportDay:            billing.NewDate(2026, time.December, 23),
		ReportTZ:             shanghai,
		VnstatTZ:             time.UTC,
		TrendDays:            7,
		NowUTC:               nowUTC,
	})
	if err != nil {
		t.Fatalf("AggregateInterfaceTrafficWithOptions: %v", err)
	}
	if res.TimezonePrecision != "hourly_exact" {
		t.Errorf("precision = %q, want hourly_exact", res.TimezonePrecision)
	}
	// CycleTotal in America/Toronto: [Dec 22 05:00 UTC, Dec 23 00:00 UTC) = 11*2 + 8*3 = 46 GiB
	if res.CycleTotal != (TrafficBytes{Rx: 46 * gib}) {
		t.Errorf("CycleTotal = %+v, want {Rx: %d}", res.CycleTotal, 46*gib)
	}
	// Beijing Dec 23: [Dec 22 16:00 UTC, Dec 23 00:00 UTC) = 8*3 = 24 GiB
	if got := res.ExactSingleDays[billing.NewDate(2026, time.December, 23)]; got != (TrafficBytes{Rx: 24 * gib}) {
		t.Errorf("ExactSingleDays Dec 23 = %+v, want {Rx: %d}", got, 24*gib)
	}
	// Beijing Dec 22: [Dec 21 16:00 UTC, Dec 22 16:00 UTC) = 13*1 + 11*2 = 35 GiB
	if got := res.ExactSingleDays[billing.NewDate(2026, time.December, 22)]; got != (TrafficBytes{Rx: 35 * gib}) {
		t.Errorf("ExactSingleDays Dec 22 = %+v, want {Rx: %d}", got, 35*gib)
	}

	// Yesterday mode intersection with CycleEndExclusiveUTC = Beijing Dec 22 23:59:59 (Dec 22 16:00 UTC)
	resYest, err := AggregateInterfaceTrafficWithOptions(payload, "eth0", AggregateOptions{
		CycleStart:           billing.NewDate(2026, time.December, 22),
		CycleEnd:             billing.NewDate(2026, time.December, 22),
		CycleEndExclusiveUTC: beijingDec23UTC,
		ResetTZ:              toronto,
		ReportDay:            billing.NewDate(2026, time.December, 22),
		ReportTZ:             shanghai,
		VnstatTZ:             time.UTC,
		TrendDays:            7,
		NowUTC:               nowUTC,
	})
	if err != nil {
		t.Fatalf("AggregateInterfaceTrafficWithOptions yesterday: %v", err)
	}
	if resYest.CycleTotal != (TrafficBytes{Rx: 22 * gib}) {
		t.Errorf("yesterday CycleTotal = %+v, want {Rx: %d}", resYest.CycleTotal, 22*gib)
	}

	// Empty intersection (yesterday in ReportTZ ended before ResetTZ cycle started) -> 0 bytes
	resEmpty, err := AggregateInterfaceTrafficWithOptions(payload, "eth0", AggregateOptions{
		CycleStart:           billing.NewDate(2026, time.December, 22),
		CycleEnd:             billing.NewDate(2026, time.December, 22),
		CycleEndExclusiveUTC: start, // Dec 21 16:00 UTC < Dec 22 05:00 UTC
		ResetTZ:              toronto,
		ReportDay:            billing.NewDate(2026, time.December, 21),
		ReportTZ:             shanghai,
		VnstatTZ:             time.UTC,
		TrendDays:            7,
		NowUTC:               nowUTC,
	})
	if err != nil {
		t.Fatalf("AggregateInterfaceTrafficWithOptions empty intersection: %v", err)
	}
	if resEmpty.CycleTotal != (TrafficBytes{}) {
		t.Errorf("empty intersection CycleTotal = %+v, want {0 0}", resEmpty.CycleTotal)
	}
}

func TestDailyApproxCoversMoreThanTwoExactSingleDays(t *testing.T) {
	toronto, err := time.LoadLocation("America/Toronto")
	if err != nil {
		t.Fatalf("load America/Toronto: %v", err)
	}
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}

	// Hourly entries cover Dec 18 00:00 UTC .. Dec 22 23:00 UTC (5 UTC days).
	// In Asia/Shanghai, full days covered up to nowUTC (Dec 23 00:00 UTC = Dec 23 08:00 CST)
	// are Dec 19, Dec 20, Dec 21, Dec 22 (24h each) and Dec 23 (8h partial).
	// Assign distinct traffic by Beijing calendar day: day * 100 Rx, day * 10 Tx per hour.
	var hours []HourEntry
	start := time.Date(2026, time.December, 18, 0, 0, 0, 0, time.UTC)
	nowUTC := time.Date(2026, time.December, 23, 0, 0, 0, 0, time.UTC)
	for ts := start; ts.Before(nowUTC); ts = ts.Add(time.Hour) {
		y, m, d := ts.Year(), int(ts.Month()), ts.Day()
		hr := ts.Hour()
		cstDay := ts.In(shanghai).Day()
		hours = append(hours, HourEntry{
			Date: &DatePayload{Year: &y, Month: &m, Day: &d},
			Time: &TimePayload{Hour: &hr, Minute: intPtr(0)},
			Rx:   int64(cstDay * 100),
			Tx:   int64(cstDay * 10),
		})
	}

	// Include older Dec 01 daily record so cycle falls back to daily_approx.
	// Also use distinct decoy values in DailyRecords to verify ExactSingleDays uses hourly data.
	payload := Payload{
		JSONVersion: "2",
		Interfaces: []InterfacePayload{
			{
				Name: "eth0",
				Traffic: &TrafficPayload{
					Day: []DayEntry{
						{Date: &DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(1)}, Rx: 5000, Tx: 500},
						{Date: &DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(19)}, Rx: 1, Tx: 1},
						{Date: &DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(20)}, Rx: 1, Tx: 1},
						{Date: &DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(21)}, Rx: 1, Tx: 1},
						{Date: &DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(22)}, Rx: 1, Tx: 1},
					},
					Hour: hours,
				},
			},
		},
	}

	res, err := AggregateInterfaceTrafficWithOptions(payload, "eth0", AggregateOptions{
		CycleStart:           billing.NewDate(2026, time.November, 22),
		CycleEnd:             billing.NewDate(2026, time.December, 21),
		CycleEndExclusiveUTC: nowUTC,
		ResetTZ:              toronto,
		ReportDay:            billing.NewDate(2026, time.December, 23),
		ReportTZ:             shanghai,
		VnstatTZ:             time.UTC,
		TrendDays:            7,
		NowUTC:               nowUTC,
	})
	if err != nil {
		t.Fatalf("AggregateInterfaceTrafficWithOptions: %v", err)
	}
	if res.TimezonePrecision != "daily_approx" {
		t.Errorf("precision = %q, want daily_approx", res.TimezonePrecision)
	}

	// Dec 18 CST started at Dec 17 16:00 UTC before hourly history, so it must NOT be marked exact.
	if _, ok := res.ExactSingleDays[billing.NewDate(2026, time.December, 18)]; ok {
		t.Errorf("Dec 18 CST is incomplete and must not appear in ExactSingleDays")
	}

	wantExact := map[billing.Date]TrafficBytes{
		billing.NewDate(2026, time.December, 19): {Rx: 24 * 19 * 100, Tx: 24 * 19 * 10},
		billing.NewDate(2026, time.December, 20): {Rx: 24 * 20 * 100, Tx: 24 * 20 * 10},
		billing.NewDate(2026, time.December, 21): {Rx: 24 * 21 * 100, Tx: 24 * 21 * 10},
		billing.NewDate(2026, time.December, 22): {Rx: 24 * 22 * 100, Tx: 24 * 22 * 10},
		billing.NewDate(2026, time.December, 23): {Rx: 8 * 23 * 100, Tx: 8 * 23 * 10},
	}
	for d, want := range wantExact {
		got, ok := res.ExactSingleDays[d]
		if !ok {
			t.Errorf("expected %s in ExactSingleDays (covered >2 days ago)", d)
			continue
		}
		if got != want {
			t.Errorf("ExactSingleDays[%s] = %+v, want %+v", d, got, want)
		}
	}
}
