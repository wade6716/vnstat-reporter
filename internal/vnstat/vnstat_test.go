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
