package common_test

import (
	"testing"
	"time"

	"github.com/joshyorko/rcc/common"
)

func TestStopwatchReportsTimeSinceCreation(t *testing.T) {
	beforeStart := time.Now()
	watch := common.Stopwatch("test")
	afterStart := time.Now()
	beforeReport := time.Now()
	elapsed := time.Duration(watch.Report())
	if min, max := beforeReport.Sub(afterStart), time.Since(beforeStart); elapsed < min || elapsed > max {
		t.Fatalf("reported %s, want between %s and %s", elapsed, min, max)
	}
}
