package sysres

import (
	"reflect"
	"testing"
)

func TestPsLines(t *testing.T) {
	got := psProcesses("    1     0  12345   0.5\n  412     1    800 150,0\n  413 x 1 1\n\n")
	if want := []process{{1, 0, 12345 << 10, 0.005}, {412, 1, 800 << 10, 1.5}}; !reflect.DeepEqual(got, want) {
		t.Errorf("read %+v, not %+v", got, want)
	}
}
