// Package billing provides timezone-aware billing cycle calculation with month-end clamping.
package billing

import (
	"fmt"
	"time"
)

// Date represents a calendar date without time-of-day or timezone ambiguity.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

// NewDate creates a calendar Date.
func NewDate(year int, month time.Month, day int) Date {
	return Date{Year: year, Month: month, Day: day}
}

// DateFromTime extracts the local calendar Date from a time.Time.
func DateFromTime(t time.Time) Date {
	y, m, d := t.Date()
	return Date{Year: y, Month: m, Day: d}
}

// ParseDate parses a strict YYYY-MM-DD date string.
func ParseDate(s string) (Date, error) {
	if len(s) != 10 {
		return Date{}, fmt.Errorf("invalid date format (expected YYYY-MM-DD): %q", s)
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return Date{}, fmt.Errorf("invalid date format (expected YYYY-MM-DD): %q", s)
	}
	return DateFromTime(t), nil
}

// String returns the ISO 8601 date string (YYYY-MM-DD).
func (d Date) String() string {
	return fmt.Sprintf("%04d-%02d-%02d", d.Year, int(d.Month), d.Day)
}

// FormatMonthDay returns MM-DD.
func (d Date) FormatMonthDay() string {
	return fmt.Sprintf("%02d-%02d", int(d.Month), d.Day)
}

func (d Date) toUTC() time.Time {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC)
}

// AddDays returns a new Date shifted by the given number of days.
func (d Date) AddDays(days int) Date {
	t := time.Date(d.Year, d.Month, d.Day+days, 0, 0, 0, 0, time.UTC)
	return DateFromTime(t)
}

// SubDays returns the number of calendar days between d and other (d - other).
func (d Date) SubDays(other Date) int {
	return int(d.toUTC().Sub(other.toUTC()) / (24 * time.Hour))
}

// Compare returns -1 if d < other, 0 if d == other, or +1 if d > other.
func (d Date) Compare(other Date) int {
	if d.Year != other.Year {
		if d.Year < other.Year {
			return -1
		}
		return 1
	}
	if d.Month != other.Month {
		if d.Month < other.Month {
			return -1
		}
		return 1
	}
	if d.Day != other.Day {
		if d.Day < other.Day {
			return -1
		}
		return 1
	}
	return 0
}

// Before returns true if d is strictly earlier than other.
func (d Date) Before(other Date) bool { return d.Compare(other) < 0 }

// BeforeOrEqual returns true if d is earlier than or equal to other.
func (d Date) BeforeOrEqual(other Date) bool { return d.Compare(other) <= 0 }

// After returns true if d is strictly later than other.
func (d Date) After(other Date) bool { return d.Compare(other) > 0 }

// AfterOrEqual returns true if d is later than or equal to other.
func (d Date) AfterOrEqual(other Date) bool { return d.Compare(other) >= 0 }

// Equal returns true if d equals other.
func (d Date) Equal(other Date) bool { return d.Compare(other) == 0 }

// DaysInMonth returns the number of days in the given year and month.
func DaysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func addMonths(year int, month time.Month, deltaMonths int) (int, time.Month) {
	total := (year*12 + int(month) - 1) + deltaMonths
	newYear := total / 12
	rem := total % 12
	if rem < 0 {
		rem += 12
		newYear--
	}
	return newYear, time.Month(rem + 1)
}

// ClampDate creates a Date clamping day to the last valid day of the given month.
func ClampDate(year int, month time.Month, day int) Date {
	lastDay := DaysInMonth(year, month)
	if day > lastDay {
		day = lastDay
	}
	return Date{Year: year, Month: month, Day: day}
}

// BillingCycle represents a monthly traffic billing cycle.
type BillingCycle struct {
	StartDate     Date
	EndDate       Date
	ReferenceDate Date
	ResetDay      int
}

// TotalDays returns the inclusive length of the billing cycle in days.
func (c BillingCycle) TotalDays() int {
	return c.EndDate.SubDays(c.StartDate) + 1
}

// ElapsedDays returns the number of elapsed days up to ReferenceDate (clamped to [1, TotalDays]).
func (c BillingCycle) ElapsedDays() int {
	days := c.ReferenceDate.SubDays(c.StartDate) + 1
	if days < 1 {
		return 1
	}
	total := c.TotalDays()
	if days > total {
		return total
	}
	return days
}

// RemainingDays returns the number of days remaining after ReferenceDate until EndDate.
func (c BillingCycle) RemainingDays() int {
	rem := c.EndDate.SubDays(c.ReferenceDate)
	if rem < 0 {
		return 0
	}
	return rem
}

// IsResetDay returns true if ReferenceDate is the first day of the billing cycle.
func (c BillingCycle) IsResetDay() bool {
	return c.ReferenceDate.Equal(c.StartDate)
}

// IsClosingDay returns true if ReferenceDate is the last day of the billing cycle.
func (c BillingCycle) IsClosingDay() bool {
	return c.ReferenceDate.Equal(c.EndDate)
}

// ResolveReportDate determines the target report cutoff date in the reset timezone.
func ResolveReportDate(nowInResetTZ time.Time, reportMode string, overrideDate *Date) Date {
	if overrideDate != nil {
		return *overrideDate
	}
	today := DateFromTime(nowInResetTZ)
	if reportMode == "yesterday" {
		return today.AddDays(-1)
	}
	return today
}

// GetBillingCycle computes the active billing cycle containing referenceDate.
// If resetDay exceeds the number of days in a month (e.g. 31 in February),
// it is automatically clamped to the last day of that month while keeping
// consecutive cycles contiguous with zero gaps or overlaps.
func GetBillingCycle(referenceDate Date, resetDay int) (BillingCycle, error) {
	if resetDay < 1 || resetDay > 31 {
		return BillingCycle{}, fmt.Errorf("reset_day must be between 1 and 31, got %d", resetDay)
	}

	thisMonthReset := ClampDate(referenceDate.Year, referenceDate.Month, resetDay)

	var startDate, endDate Date
	if referenceDate.AfterOrEqual(thisMonthReset) {
		startDate = thisMonthReset
		nextYear, nextMonth := addMonths(referenceDate.Year, referenceDate.Month, 1)
		nextReset := ClampDate(nextYear, nextMonth, resetDay)
		endDate = nextReset.AddDays(-1)
	} else {
		prevYear, prevMonth := addMonths(referenceDate.Year, referenceDate.Month, -1)
		startDate = ClampDate(prevYear, prevMonth, resetDay)
		endDate = thisMonthReset.AddDays(-1)
	}

	return BillingCycle{
		StartDate:     startDate,
		EndDate:       endDate,
		ReferenceDate: referenceDate,
		ResetDay:      resetDay,
	}, nil
}

// GetPreviousBillingCycle computes the complete billing cycle immediately preceding cycle.
func GetPreviousBillingCycle(cycle BillingCycle) BillingCycle {
	prevEnd := cycle.StartDate.AddDays(-1)
	prev, err := GetBillingCycle(prevEnd, cycle.ResetDay)
	if err != nil {
		panic(err)
	}
	return prev
}
