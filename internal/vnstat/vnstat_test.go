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
