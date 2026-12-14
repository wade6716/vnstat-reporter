// Package vnstat handles vnStat CLI execution, JSON parsing, and timezone-aware traffic aggregation.
package vnstat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/wade6716/vnstat-reporter/internal/billing"
)

// VnstatError is returned when vnStat cannot be executed or its output cannot be parsed.
type VnstatError struct {
	Message string
	Cause   error
}

func (e *VnstatError) Error() string {
	return e.Message
}

func (e *VnstatError) Unwrap() error {
	return e.Cause
}

// TrafficBytes stores raw RX and TX traffic counters in bytes.
type TrafficBytes struct {
	Rx int64
	Tx int64
}

// Add returns the sum of two TrafficBytes counters.
func (tb TrafficBytes) Add(other TrafficBytes) TrafficBytes {
	return TrafficBytes{Rx: tb.Rx + other.Rx, Tx: tb.Tx + other.Tx}
}

// Total returns Rx + Tx in bytes.
func (tb TrafficBytes) Total() int64 {
	return tb.Rx + tb.Tx
}

// InterfaceTraffic holds aggregated traffic data for a single network interface.
type InterfaceTraffic struct {
	Interface         string
	CycleTotal        TrafficBytes
	DailyRecords      map[billing.Date]TrafficBytes
	ExactSingleDays   map[billing.Date]TrafficBytes
	TimezonePrecision string // "exact", "hourly_exact", or "daily_approx"
}

// TimeBucket represents a single fixed-duration traffic bucket (5-minute or 1-hour) anchored in UTC.
type TimeBucket struct {
	StartUTC time.Time
	Duration time.Duration
	Traffic  TrafficBytes
}

// InterfaceSeries holds chronologically sorted 5-minute and hourly time-series buckets for one interface.
type InterfaceSeries struct {
	Interface  string
	FiveMinute []TimeBucket
	Hourly     []TimeBucket
}

// flexString unmarshals either a JSON string ("2") or JSON number (2) into a string.
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = ""
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*f = flexString(s)
		return nil
	}
	*f = flexString(string(trimmed))
	return nil
}

// Payload models the JSON output of `vnstat --json` (both v1 and v2).
type Payload struct {
	JSONVersion flexString         `json:"jsonversion"`
	Interfaces  []InterfacePayload `json:"interfaces"`
}

// InterfacePayload represents one entry in the vnStat `interfaces` array.
type InterfacePayload struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Traffic *TrafficPayload `json:"traffic"`
}

// TrafficPayload represents the `traffic` object of an interface.
type TrafficPayload struct {
	FiveMinute []HourEntry `json:"fiveminute"`
	Day        []DayEntry  `json:"day"`
	Days       []DayEntry  `json:"days"`
	Hour       []HourEntry `json:"hour"`
	Hours      []HourEntry `json:"hours"`
}

// DatePayload represents a vnStat JSON date object.
type DatePayload struct {
	Year  *int `json:"year"`
	Month *int `json:"month"`
	Day   *int `json:"day"`
}

// TimePayload represents a vnStat JSON time object.
type TimePayload struct {
	Hour   *int `json:"hour"`
	Minute *int `json:"minute"`
}

// DayEntry represents a daily record in vnStat JSON.
type DayEntry struct {
	Date *DatePayload `json:"date"`
	Rx   int64        `json:"rx"`
	Tx   int64        `json:"tx"`
}

// HourEntry represents an hourly record in vnStat JSON.
type HourEntry struct {
	Date *DatePayload `json:"date"`
	Time *TimePayload `json:"time"`
	Rx   int64        `json:"rx"`
	Tx   int64        `json:"tx"`
}

type hourlyRecord struct {
	atUTC time.Time
	tb    TrafficBytes
}

func runVnstatJSON(vnstatBin string, iface string, timeout time.Duration) (Payload, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, vnstatBin, "-i", iface, "--json")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return Payload{}, &VnstatError{
				Message: fmt.Sprintf("vnStat command timed out after %ds for interface %q.", int(timeout.Seconds()), iface),
				Cause:   ctx.Err(),
			}
		}
		var execErr *exec.Error
		if errors.As(err, &execErr) && errors.Is(execErr.Err, exec.ErrNotFound) {
			return Payload{}, &VnstatError{
				Message: fmt.Sprintf("vnStat binary not found: %q. Please install vnstat first.", vnstatBin),
				Cause:   err,
			}
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			errMsg := strings.TrimSpace(stderr.String())
			if errMsg == "" {
				errMsg = strings.TrimSpace(stdout.String())
			}
			return Payload{}, &VnstatError{
				Message: fmt.Sprintf("vnStat failed for interface %q (exit code %d): %s", iface, exitErr.ExitCode(), errMsg),
				Cause:   err,
			}
		}
		return Payload{}, &VnstatError{
			Message: fmt.Sprintf("vnStat execution error for interface %q: %v", iface, err),
			Cause:   err,
		}
	}

	var payload Payload
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		return Payload{}, &VnstatError{
			Message: fmt.Sprintf("Failed to parse vnStat JSON output for interface %q: %v", iface, err),
			Cause:   err,
		}
	}
	return payload, nil
}

func extractInterfaceSection(data Payload, iface string) (*TrafficPayload, int64, error) {
	jsonVersion := string(data.JSONVersion)
	if jsonVersion == "" {
		jsonVersion = "2"
	}
	var multiplier int64 = 1
	if jsonVersion == "1" {
		multiplier = 1024
	}

	if len(data.Interfaces) == 0 {
		return nil, 0, &VnstatError{
			Message: fmt.Sprintf("vnStat returned no interface data for %q.", iface),
		}
	}

	selected := data.Interfaces[0]
	for _, item := range data.Interfaces {
		name := item.Name
		if name == "" {
			name = item.ID
		}
		if name == iface {
			selected = item
			break
		}
	}

	if selected.Traffic == nil {
		return nil, 0, &VnstatError{
			Message: fmt.Sprintf("vnStat JSON missing 'traffic' section for interface %q.", iface),
		}
	}
	return selected.Traffic, multiplier, nil
}

func parseDailyRecords(traffic *TrafficPayload, multiplier int64) map[billing.Date]TrafficBytes {
	rawDays := traffic.Day
	if rawDays == nil {
		rawDays = traffic.Days
	}

	records := make(map[billing.Date]TrafficBytes)
	for _, item := range rawDays {
		if item.Date == nil || item.Date.Year == nil || item.Date.Month == nil || item.Date.Day == nil {
			continue
		}
		y, m, d := *item.Date.Year, *item.Date.Month, *item.Date.Day
		if m < 1 || m > 12 || d < 1 || d > billing.DaysInMonth(y, time.Month(m)) {
			continue
		}
		recDate := billing.NewDate(y, time.Month(m), d)
		tb := TrafficBytes{Rx: item.Rx * multiplier, Tx: item.Tx * multiplier}
		records[recDate] = records[recDate].Add(tb)
	}
	return records
}

func parseTimeBuckets(raw []HourEntry, multiplier int64, vnstatTZ *time.Location, duration time.Duration) []TimeBucket {
	if len(raw) == 0 {
		return nil
	}
	if vnstatTZ == nil {
		vnstatTZ = time.UTC
	}

	byTime := make(map[int64]TimeBucket, len(raw))
	for _, item := range raw {
		if item.Date == nil || item.Time == nil {
			continue
		}
		if item.Date.Year == nil || item.Date.Month == nil || item.Date.Day == nil || item.Time.Hour == nil {
			continue
		}
		y, m, d := *item.Date.Year, *item.Date.Month, *item.Date.Day
		hour := *item.Time.Hour
		minute := 0
		if item.Time.Minute != nil {
			minute = *item.Time.Minute
		}
		if m < 1 || m > 12 || d < 1 || d > billing.DaysInMonth(y, time.Month(m)) || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
			continue
		}
		localDT := time.Date(y, time.Month(m), d, hour, minute, 0, 0, vnstatTZ)
		utcDT := localDT.UTC()
		key := utcDT.Unix()
		tb := TrafficBytes{Rx: item.Rx * multiplier, Tx: item.Tx * multiplier}
		if existing, ok := byTime[key]; ok {
			existing.Traffic = existing.Traffic.Add(tb)
			byTime[key] = existing
		} else {
			byTime[key] = TimeBucket{StartUTC: utcDT, Duration: duration, Traffic: tb}
		}
	}

	buckets := make([]TimeBucket, 0, len(byTime))
	for _, b := range byTime {
		buckets = append(buckets, b)
	}
	sort.Slice(buckets, func(i, j int) bool {
		return buckets[i].StartUTC.Before(buckets[j].StartUTC)
	})
	return buckets
}

func parseHourlyRecords(traffic *TrafficPayload, multiplier int64, vnstatTZ *time.Location) []hourlyRecord {
	rawHours := traffic.Hour
	if len(rawHours) == 0 {
		rawHours = traffic.Hours
	}
	buckets := parseTimeBuckets(rawHours, multiplier, vnstatTZ, time.Hour)
	if len(buckets) == 0 {
		return nil
	}
	entries := make([]hourlyRecord, len(buckets))
	for i, b := range buckets {
		entries[i] = hourlyRecord{atUTC: b.StartUTC, tb: b.Traffic}
	}
	return entries
}

// AggregateOptions configures decoupled cycle-total aggregation (in ResetTZ) and
// daily breakdown aggregation (in ReportTZ).
type AggregateOptions struct {
	CycleStart           billing.Date
	CycleEnd             billing.Date   // Inclusive cutoff date in ResetTZ for daily-record fallback
	CycleEndExclusiveUTC time.Time      // Optional explicit exclusive UTC end bound for CycleTotal
	ResetTZ              *time.Location // Timezone for billing cycle totals (defaults to time.UTC)
	ReportDay            billing.Date   // Cutoff calendar day in ReportTZ for daily breakdown (defaults to CycleEnd)
	ReportTZ             *time.Location // Timezone for daily breakdown (defaults to ResetTZ)
	VnstatTZ             *time.Location // Timezone used by vnStat timestamps (defaults to time.UTC)
	TrendDays            int            // Number of recent days requested (ensures multi-day ExactSingleDays coverage)
	NowUTC               time.Time
}

func minDate(a, b billing.Date) billing.Date {
	if a.Before(b) {
		return a
	}
	return b
}

func maxDate(a, b billing.Date) billing.Date {
	if a.After(b) {
		return a
	}
	return b
}

func sameLocation(a, b *time.Location) bool {
	return a == b || (a != nil && b != nil && a.String() == b.String())
}

func dayStartUTC(d billing.Date, loc *time.Location) time.Time {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, loc).UTC()
}

func dayEndExclusiveUTC(d billing.Date, loc *time.Location) time.Time {
	return dayStartUTC(d.AddDays(1), loc)
}

func offsetsMatch(startDate, endDate billing.Date, locA, locB *time.Location) bool {
	if endDate.Before(startDate) {
		startDate, endDate = endDate, startDate
	}
	midDate := startDate.AddDays(endDate.SubDays(startDate) / 2)
	probeDates := []billing.Date{startDate, endDate, midDate}
	for _, d := range probeDates {
		_, offA := time.Date(d.Year, d.Month, d.Day, 12, 0, 0, 0, locA).Zone()
		_, offB := time.Date(d.Year, d.Month, d.Day, 12, 0, 0, 0, locB).Zone()
		if offA != offB {
			return false
		}
	}
	return true
}

func aggregateFromHoursRange(hourlyEntries []hourlyRecord, startUTC, endExclusiveUTC time.Time, targetTZ *time.Location) map[billing.Date]TrafficBytes {
	buckets := make(map[billing.Date]TrafficBytes)
	for _, entry := range hourlyEntries {
		if !entry.atUTC.Before(startUTC) && entry.atUTC.Before(endExclusiveUTC) {
			localDate := billing.DateFromTime(entry.atUTC.In(targetTZ))
			buckets[localDate] = buckets[localDate].Add(entry.tb)
		}
	}
	return buckets
}

func dayCoveredByHours(targetDay billing.Date, hourlyEntries []hourlyRecord, targetTZ *time.Location, nowUTC time.Time) bool {
	if len(hourlyEntries) == 0 {
		return false
	}
	earliestUTC := hourlyEntries[0].atUTC
	latestUTC := hourlyEntries[len(hourlyEntries)-1].atUTC

	startUTC := dayStartUTC(targetDay, targetTZ)
	endExclUTC := dayEndExclusiveUTC(targetDay, targetTZ)

	effectiveEndUTC := endExclUTC
	if nowUTC.Before(effectiveEndUTC) {
		effectiveEndUTC = nowUTC
	}
	if effectiveEndUTC.Before(startUTC) {
		return false
	}

	return !earliestUTC.After(startUTC) && !latestUTC.Add(time.Hour).Before(effectiveEndUTC)
}

// AggregateInterfaceTrafficWithOptions aggregates traffic from parsed vnStat JSON
// with decoupled billing-cycle timezone (ResetTZ) and daily-report timezone (ReportTZ).
func AggregateInterfaceTrafficWithOptions(
	data Payload,
	iface string,
	opts AggregateOptions,
) (InterfaceTraffic, error) {
	traffic, multiplier, err := extractInterfaceSection(data, iface)
	if err != nil {
		return InterfaceTraffic{}, err
	}

	resetTZ := opts.ResetTZ
	if resetTZ == nil {
		resetTZ = time.UTC
	}
	reportTZ := opts.ReportTZ
	if reportTZ == nil {
		reportTZ = resetTZ
	}
	vnstatTZ := opts.VnstatTZ
	if vnstatTZ == nil {
		vnstatTZ = time.UTC
	}

	nowUTC := opts.NowUTC
	if nowUTC.IsZero() {
		nowUTC = time.Now().UTC()
	} else {
		nowUTC = nowUTC.UTC()
	}

	cycleStart := opts.CycleStart
	cycleEnd := opts.CycleEnd
	reportDay := opts.ReportDay
	if reportDay == (billing.Date{}) {
		reportDay = cycleEnd
	}
	sameReportReset := sameLocation(reportTZ, resetTZ)

	dayRecords := parseDailyRecords(traffic, multiplier)
	hourlyEntries := parseHourlyRecords(traffic, multiplier, vnstatTZ)

	hasOlderVnstatDays := false
	if len(hourlyEntries) > 0 {
		earliestDayInVnstatTZ := billing.DateFromTime(hourlyEntries[0].atUTC.In(vnstatTZ))
		for d := range dayRecords {
			if d.Before(earliestDayInVnstatTZ) {
				hasOlderVnstatDays = true
				break
			}
		}
	}

	// Part A: Aggregate CycleTotal and TimezonePrecision strictly in resetTZ.
	rangeStartUTC := dayStartUTC(cycleStart, resetTZ)
	cycleMaxEndExclUTC := dayEndExclusiveUTC(cycleEnd, resetTZ)
	rangeEndExclUTC := cycleMaxEndExclUTC
	if !opts.CycleEndExclusiveUTC.IsZero() {
		customEnd := opts.CycleEndExclusiveUTC.UTC()
		if customEnd.Before(rangeEndExclUTC) {
			rangeEndExclUTC = customEnd
		}
	}
	effectiveRangeEndExclUTC := rangeEndExclUTC
	if nowUTC.Before(effectiveRangeEndExclUTC) {
		effectiveRangeEndExclUTC = nowUTC
	}
	subDayCutoff := !opts.CycleEndExclusiveUTC.IsZero() &&
		effectiveRangeEndExclUTC.Before(cycleMaxEndExclUTC) &&
		effectiveRangeEndExclUTC.Before(nowUTC)

	var cycleTotal TrafficBytes
	var precision string
	var cycleHourlyBuckets map[billing.Date]TrafficBytes

	switch {
	case !opts.CycleEndExclusiveUTC.IsZero() && !effectiveRangeEndExclUTC.After(rangeStartUTC):
		// Explicit cutoff ended before the cycle started (e.g., yesterday in ReportTZ precedes ResetTZ cycle start).
		precision = "exact"
	case offsetsMatch(cycleStart, cycleEnd, resetTZ, vnstatTZ) && !subDayCutoff:
		for d, tb := range dayRecords {
			if !d.Before(cycleStart) && !d.After(cycleEnd) {
				cycleTotal = cycleTotal.Add(tb)
			}
		}
		precision = "exact"
	case !effectiveRangeEndExclUTC.After(rangeStartUTC):
		precision = "exact"
	default:
		hourlyCovered := false
		if len(hourlyEntries) > 0 {
			earliestUTC := hourlyEntries[0].atUTC
			latestUTC := hourlyEntries[len(hourlyEntries)-1].atUTC
			earliestDayInResetTZ := billing.DateFromTime(earliestUTC.In(resetTZ))

			hasOlderDays := false
			for d := range dayRecords {
				if d.Before(earliestDayInResetTZ) {
					hasOlderDays = true
					break
				}
			}

			rangeStartCovered := !earliestUTC.After(rangeStartUTC) || (!hasOlderDays && !earliestDayInResetTZ.Before(cycleStart))
			rangeEndCovered := !latestUTC.Add(time.Hour).Before(effectiveRangeEndExclUTC)
			if rangeStartCovered && rangeEndCovered {
				cycleHourlyBuckets = aggregateFromHoursRange(hourlyEntries, rangeStartUTC, effectiveRangeEndExclUTC, resetTZ)
				for _, tb := range cycleHourlyBuckets {
					cycleTotal = cycleTotal.Add(tb)
				}
				precision = "hourly_exact"
				hourlyCovered = true
			}
		}
		if !hourlyCovered {
			fallbackEnd := cycleEnd
			if subDayCutoff {
				fallbackEnd = minDate(cycleEnd, billing.DateFromTime(effectiveRangeEndExclUTC.Add(-time.Second).In(resetTZ)))
			}
			for d, tb := range dayRecords {
				if !d.Before(cycleStart) && !d.After(fallbackEnd) {
					cycleTotal = cycleTotal.Add(tb)
				}
			}
			precision = "daily_approx"
		}
	}

	// Part B: Aggregate DailyRecords and ExactSingleDays in reportTZ.
	trendSpan := opts.TrendDays - 1
	if trendSpan < 1 {
		trendSpan = 1
	}
	dailyWindowStart := reportDay.AddDays(-trendSpan)
	dailyMin := cycleStart
	dailyMax := cycleEnd
	if !sameReportReset {
		dailyMin = minDate(cycleStart, dailyWindowStart)
		dailyMax = maxDate(cycleEnd, reportDay)
	}

	probeStart := minDate(dailyMin, dailyWindowStart)
	probeEnd := maxDate(dailyMax, reportDay)

	var dailyRecords map[billing.Date]TrafficBytes
	var exactSingleDays map[billing.Date]TrafficBytes

	if offsetsMatch(probeStart, probeEnd, reportTZ, vnstatTZ) {
		dailyRecords = make(map[billing.Date]TrafficBytes)
		for d, tb := range dayRecords {
			if !d.Before(dailyMin) && !d.After(dailyMax) {
				dailyRecords[d] = tb
			}
		}
		exactSingleDays = map[billing.Date]TrafficBytes{}
	} else {
		exactSingleDays = make(map[billing.Date]TrafficBytes)
		if precision == "hourly_exact" && sameReportReset {
			for d, tb := range cycleHourlyBuckets {
				exactSingleDays[d] = tb
			}
		}

		if len(hourlyEntries) > 0 {
			earliestReportDay := billing.DateFromTime(hourlyEntries[0].atUTC.In(reportTZ))
			firstCand := minDate(earliestReportDay, dailyWindowStart)
			lastCand := maxDate(reportDay, cycleEnd)
			latestUTC := hourlyEntries[len(hourlyEntries)-1].atUTC

			for d := firstCand; !d.After(lastCand); d = d.AddDays(1) {
				dStart := dayStartUTC(d, reportTZ)
				dEnd := dayEndExclusiveUTC(d, reportTZ)
				if nowUTC.Before(dEnd) {
					dEnd = nowUTC
				}
				if dEnd.Before(dStart) {
					continue
				}
				covered := dayCoveredByHours(d, hourlyEntries, reportTZ, nowUTC)
				if !covered && !hasOlderVnstatDays && !d.Before(earliestReportDay) && !latestUTC.Add(time.Hour).Before(dEnd) {
					// Brand-new vnStat DB with no older daily records: hourly history is complete from boot.
					covered = true
				}
				if covered {
					buckets := aggregateFromHoursRange(hourlyEntries, dStart, dEnd, reportTZ)
					exactSingleDays[d] = buckets[d]
				}
			}
		}

		if precision == "hourly_exact" && sameReportReset {
			dailyRecords = cycleHourlyBuckets
		} else if precision == "hourly_exact" {
			dailyRecords = make(map[billing.Date]TrafficBytes, len(exactSingleDays))
			if hasOlderVnstatDays {
				for d, tb := range dayRecords {
					if !d.Before(dailyMin) && !d.After(dailyMax) {
						dailyRecords[d] = tb
					}
				}
			}
			for d, tb := range exactSingleDays {
				dailyRecords[d] = tb
			}
		} else {
			dailyRecords = make(map[billing.Date]TrafficBytes)
			for d, tb := range dayRecords {
				if !d.Before(dailyMin) && !d.After(dailyMax) {
					dailyRecords[d] = tb
				}
			}
		}
	}

	return InterfaceTraffic{
		Interface:         iface,
		CycleTotal:        cycleTotal,
		DailyRecords:      dailyRecords,
		ExactSingleDays:   exactSingleDays,
		TimezonePrecision: precision,
	}, nil
}

// AggregateInterfaceTraffic aggregates traffic from parsed vnStat JSON with timezone awareness.
func AggregateInterfaceTraffic(
	data Payload,
	iface string,
	startDate billing.Date,
	endDate billing.Date,
	resetTZ *time.Location,
	vnstatTZ *time.Location,
	nowUTC time.Time,
) (InterfaceTraffic, error) {
	return AggregateInterfaceTrafficWithOptions(data, iface, AggregateOptions{
		CycleStart: startDate,
		CycleEnd:   endDate,
		ResetTZ:    resetTZ,
		ReportDay:  endDate,
		ReportTZ:   resetTZ,
		VnstatTZ:   vnstatTZ,
		NowUTC:     nowUTC,
	})
}

// FetchRawInterfaces runs vnStat once per interface and returns parsed payloads.
func FetchRawInterfaces(vnstatBin string, interfaces []string) (map[string]Payload, error) {
	result := make(map[string]Payload, len(interfaces))
	for _, iface := range interfaces {
		payload, err := runVnstatJSON(vnstatBin, iface, 15*time.Second)
		if err != nil {
			return nil, err
		}
		result[iface] = payload
	}
	return result, nil
}

// AggregateRawInterfacesWithOptions aggregates traffic for multiple interfaces from pre-fetched vnStat payloads.
func AggregateRawInterfacesWithOptions(
	rawByIface map[string]Payload,
	interfaces []string,
	opts AggregateOptions,
) ([]InterfaceTraffic, error) {
	results := make([]InterfaceTraffic, 0, len(interfaces))
	for _, iface := range interfaces {
		res, err := AggregateInterfaceTrafficWithOptions(
			rawByIface[iface],
			iface,
			opts,
		)
		if err != nil {
			return nil, err
		}
		results = append(results, res)
	}
	return results, nil
}

// AggregateRawInterfaces aggregates traffic for multiple interfaces from pre-fetched vnStat payloads.
func AggregateRawInterfaces(
	rawByIface map[string]Payload,
	interfaces []string,
	startDate billing.Date,
	endDate billing.Date,
	resetTZ *time.Location,
	vnstatTZ *time.Location,
	nowUTC time.Time,
) ([]InterfaceTraffic, error) {
	return AggregateRawInterfacesWithOptions(rawByIface, interfaces, AggregateOptions{
		CycleStart: startDate,
		CycleEnd:   endDate,
		ResetTZ:    resetTZ,
		ReportDay:  endDate,
		ReportTZ:   resetTZ,
		VnstatTZ:   vnstatTZ,
		NowUTC:     nowUTC,
	})
}

// ExtractInterfaceSeries extracts 5-minute and hourly time-series buckets for a single interface.
func ExtractInterfaceSeries(data Payload, iface string, vnstatTZ *time.Location) (InterfaceSeries, error) {
	traffic, multiplier, err := extractInterfaceSection(data, iface)
	if err != nil {
		return InterfaceSeries{}, err
	}

	rawHours := traffic.Hour
	if len(rawHours) == 0 {
		rawHours = traffic.Hours
	}

	return InterfaceSeries{
		Interface:  iface,
		FiveMinute: parseTimeBuckets(traffic.FiveMinute, multiplier, vnstatTZ, 5*time.Minute),
		Hourly:     parseTimeBuckets(rawHours, multiplier, vnstatTZ, time.Hour),
	}, nil
}

// ExtractRawSeries extracts 5-minute and hourly time-series buckets for multiple interfaces from pre-fetched payloads.
func ExtractRawSeries(
	rawByIface map[string]Payload,
	interfaces []string,
	vnstatTZ *time.Location,
) ([]InterfaceSeries, error) {
	results := make([]InterfaceSeries, 0, len(interfaces))
	for _, iface := range interfaces {
		s, err := ExtractInterfaceSeries(rawByIface[iface], iface, vnstatTZ)
		if err != nil {
			return nil, err
		}
		results = append(results, s)
	}
	return results, nil
}
