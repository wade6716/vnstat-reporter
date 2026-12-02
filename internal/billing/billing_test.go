package billing

import (
	"testing"
	"time"
	_ "time/tzdata"
)

func TestClampDateFebNonLeapAndLeap(t *testing.T) {
	cases := []struct {
		year  int
		month time.Month
		day   int
		want  Date
	}{
		{2025, time.February, 31, NewDate(2025, time.February, 28)},
		{2024, time.February, 31, NewDate(2024, time.February, 29)},
		{2025, time.April, 31, NewDate(2025, time.April, 30)},
		{2025, time.March, 31, NewDate(2025, time.March, 31)},
	}
	for _, tc := range cases {
		got := ClampDate(tc.year, tc.month, tc.day)
		if !got.Equal(tc.want) {
			t.Errorf("ClampDate(%d, %d, %d) = %s, want %s", tc.year, tc.month, tc.day, got, tc.want)
		}
	}
}

func TestStandardResetDayBeforeAndAfter(t *testing.T) {
	c1, err := GetBillingCycle(NewDate(2026, time.December, 22), 22)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !c1.StartDate.Equal(NewDate(2026, time.December, 22)) || !c1.EndDate.Equal(NewDate(2027, time.January, 21)) {
		t.Fatalf("unexpected cycle c1: %+v", c1)
	}
	if !c1.IsResetDay() || c1.IsClosingDay() {
		t.Errorf("unexpected flags for c1: reset=%v closing=%v", c1.IsResetDay(), c1.IsClosingDay())
	}
	if c1.ElapsedDays() != 1 || c1.TotalDays() != 31 || c1.RemainingDays() != 30 {
		t.Errorf("unexpected days for c1: elapsed=%d total=%d rem=%d", c1.ElapsedDays(), c1.TotalDays(), c1.RemainingDays())
	}

	c2, err := GetBillingCycle(NewDate(2026, time.December, 21), 22)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !c2.StartDate.Equal(NewDate(2026, time.November, 22)) || !c2.EndDate.Equal(NewDate(2026, time.December, 21)) {
		t.Fatalf("unexpected cycle c2: %+v", c2)
	}
	if c2.IsResetDay() || !c2.IsClosingDay() {
		t.Errorf("unexpected flags for c2: reset=%v closing=%v", c2.IsResetDay(), c2.IsClosingDay())
	}
	if c2.ElapsedDays() != 30 || c2.RemainingDays() != 0 {
		t.Errorf("unexpected days for c2: elapsed=%d rem=%d", c2.ElapsedDays(), c2.RemainingDays())
	}
}

func TestResetDay31ContiguousAcrossEntireYear(t *testing.T) {
	for _, year := range []int{2024, 2025} {
		cur := NewDate(year, time.January, 1)
		end := NewDate(year, time.December, 31)
		for cur.BeforeOrEqual(end) {
			cycle, err := GetBillingCycle(cur, 31)
			if err != nil {
				t.Fatalf("GetBillingCycle(%s, 31): %v", cur, err)
			}
			if !cycle.StartDate.BeforeOrEqual(cur) || !cycle.EndDate.AfterOrEqual(cur) {
				t.Fatalf("date %s outside cycle %s~%s", cur, cycle.StartDate, cycle.EndDate)
			}
			prev := GetPreviousBillingCycle(cycle)
			if !prev.EndDate.AddDays(1).Equal(cycle.StartDate) {
				t.Fatalf("gap/overlap between %s~%s and %s~%s", prev.StartDate, prev.EndDate, cycle.StartDate, cycle.EndDate)
			}
			cur = cur.AddDays(1)
		}
	}
}

func TestResetDay31FebruaryBoundary(t *testing.T) {
	cBefore, err := GetBillingCycle(NewDate(2025, time.February, 27), 31)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cBefore.StartDate.Equal(NewDate(2025, time.January, 31)) || !cBefore.EndDate.Equal(NewDate(2025, time.February, 27)) || !cBefore.IsClosingDay() {
		t.Errorf("unexpected cBefore: %+v", cBefore)
	}

	cOn, err := GetBillingCycle(NewDate(2025, time.February, 28), 31)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cOn.StartDate.Equal(NewDate(2025, time.February, 28)) || !cOn.EndDate.Equal(NewDate(2025, time.March, 30)) || !cOn.IsResetDay() {
		t.Errorf("unexpected cOn: %+v", cOn)
	}
}

func TestResolveReportDateRespectsTimezone(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatalf("load America/Los_Angeles: %v", err)
	}

	utcNow := time.Date(2026, time.December, 21, 17, 0, 0, 0, time.UTC)
	shanghaiNow := utcNow.In(shanghai)
	laNow := utcNow.In(la)

	if got := ResolveReportDate(shanghaiNow, "today", nil); !got.Equal(NewDate(2026, time.December, 22)) {
		t.Errorf("shanghai today = %s, want 2026-12-22", got)
	}
	if got := ResolveReportDate(shanghaiNow, "yesterday", nil); !got.Equal(NewDate(2026, time.December, 21)) {
		t.Errorf("shanghai yesterday = %s, want 2026-12-21", got)
	}
	if got := ResolveReportDate(laNow, "today", nil); !got.Equal(NewDate(2026, time.December, 21)) {
		t.Errorf("la today = %s, want 2026-12-21", got)
	}
	if got := ResolveReportDate(laNow, "yesterday", nil); !got.Equal(NewDate(2026, time.December, 20)) {
		t.Errorf("la yesterday = %s, want 2026-12-20", got)
	}
}
