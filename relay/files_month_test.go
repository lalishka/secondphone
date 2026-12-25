package relay_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// monthRun is relay/deploy/files-month.sh with a folder in place of the
// server: counters, boot id, sum and switches are all files in it.
type monthRun struct {
	t   *testing.T
	dir string
	env map[string]string
}

func newMonthRun(t *testing.T) *monthRun {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	m := &monthRun{t: t, dir: t.TempDir()}
	m.env = map[string]string{"LIMIT_GB": "800", "IFACE": "eth0", "MONTH": "2026-12", "NET": m.dir + "/net",
		"NEW_MONTH_RUNS": "3", "BOOT_ID": m.dir + "/boot", "STATE": m.dir + "/lib/state", "FILES_OFF": m.dir + "/etc/files-off"}
	m.boot("a1")
	return m
}

func (m *monthRun) write(name, text string) {
	m.t.Helper()
	path := filepath.Join(m.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0644); err != nil {
		m.t.Fatal(err)
	}
}

func (m *monthRun) boot(id string) { m.write("boot", id+"\n") }

func (m *monthRun) has(name string) bool {
	_, err := os.Stat(filepath.Join(m.dir, name))
	return err == nil
}

// run sets the counters, in GB, runs the script and returns the month's sum in GB.
func (m *monthRun) run(rx, tx int) (int, error) {
	m.t.Helper()
	m.write("net/eth0/statistics/rx_bytes", strconv.Itoa(rx*1e9)+"\n")
	m.write("net/eth0/statistics/tx_bytes", strconv.Itoa(tx*1e9)+"\n")
	cmd := exec.Command("bash", "deploy/files-month.sh")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	for k, v := range m.env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		m.t.Logf("%s", out)
		return 0, err
	}
	raw, _ := os.ReadFile(m.env["STATE"])
	f := strings.Fields(string(raw))
	in, _ := strconv.Atoi(f[1])
	out, _ := strconv.Atoi(f[2])
	return (in + out) / 1e9, nil
}

func (m *monthRun) want(rx, tx, sum int, off bool) {
	m.t.Helper()
	got, err := m.run(rx, tx)
	if err != nil || got != sum || m.has("etc/files-off.month") != off {
		m.t.Fatalf("counters %d+%d: sum %d (%v), off %v; want %d, %v", rx, tx, got, err, m.has("etc/files-off.month"), sum, off)
	}
}

func TestMonthAmountStopsFilesUntilTheNextMonth(t *testing.T) {
	m := newMonthRun(t)
	// What the counters hold before the first run may be of any month.
	m.want(700, 900, 0, false)
	m.want(800, 1100, 300, false)
	m.want(800, 1100, 300, false) // nothing new
	// A restart begins the counters at 0; the sum goes on, also when they are past the old ones already.
	m.boot("b2")
	m.want(10, 20, 330, false)
	m.boot("c3")
	m.want(150, 200, 680, false)
	m.want(210, 260, 800, true)
	m.boot("d4")
	m.want(0, 1, 801, true)
	// The new month counts from its first run, and opens the files once it has lasted.
	m.env["MONTH"] = "2027-01"
	m.want(1, 2, 801, true)
	m.want(2, 2, 801, true)
	m.want(2, 3, 4, false)
}

// A clock that is wrong for a while, by a month or by more, before or after:
// a stop stays, nothing is lost from the sum, and no one has to repair it.
func TestMonthAmountSurvivesAWrongClock(t *testing.T) {
	for _, wrong := range []string{"2027-01", "2026-11", "2031-05"} {
		t.Run(wrong, func(t *testing.T) {
			m := newMonthRun(t)
			m.want(0, 0, 0, false)
			m.want(300, 500, 800, true)
			m.env["MONTH"] = wrong
			m.want(300, 501, 800, true)
			m.boot("b2")
			m.want(0, 2, 800, true)
			m.env["MONTH"] = "2026-12"
			m.want(0, 3, 804, true)
			// The runs of the wrong month are forgotten: the real one lasts anew.
			m.env["MONTH"] = "2027-01"
			m.want(0, 4, 804, true)
			m.want(0, 5, 804, true)
			m.want(0, 6, 3, false)
		})
	}
}

// Below the limit before, the traffic under the wrong clock still counts when it is right.
func TestMonthAmountCountsWhatPassedUnderAWrongClock(t *testing.T) {
	m := newMonthRun(t)
	m.want(0, 0, 0, false)
	m.want(0, 795, 795, false)
	m.env["MONTH"] = "2027-01"
	m.want(0, 801, 795, false)
	m.env["MONTH"] = "2026-12"
	m.want(0, 801, 801, true)
}

// A clock that was ahead and is put right for good: the sum is kept.
func TestMonthAmountKeepsTheSumWhenTheMonthGoesBackForGood(t *testing.T) {
	m := newMonthRun(t)
	m.want(0, 0, 0, false)
	m.want(0, 800, 800, true)
	m.env["MONTH"] = "2026-11"
	for range 2 {
		m.want(0, 801, 800, true)
	}
	m.want(0, 802, 802, true)
	m.env["MONTH"] = "2026-12"
	m.want(0, 802, 802, true)
}

// One counter that starts anew without a restart does not hide behind the other.
func TestMonthAmountCountsBothWaysByThemselves(t *testing.T) {
	m := newMonthRun(t)
	m.want(100, 100, 0, false)
	m.want(5, 300, 205, false)
}

func TestTheOwnersSwitchIsNotTouched(t *testing.T) {
	m := newMonthRun(t)
	m.write("etc/files-off", "")
	m.want(0, 0, 0, false)
	m.want(500, 500, 1000, true)
	m.env["MONTH"] = "2027-01"
	m.want(500, 501, 1000, true)
	m.want(500, 501, 1000, true)
	m.want(500, 501, 1, false)
	if !m.has("etc/files-off") {
		t.Fatal("the new month took the owner's switch away")
	}
}

func TestMonthAmountChangesNothingOnBadInput(t *testing.T) {
	for name, spoil := range map[string]func(m *monthRun){
		"limit":     func(m *monthRun) { m.env["LIMIT_GB"] = "lots" },
		"zero":      func(m *monthRun) { m.env["LIMIT_GB"] = "0" },
		"interface": func(m *monthRun) { m.env["IFACE"] = "eth9" },
		"sum":       func(m *monthRun) { m.write("lib/state", "2026-12 many\n") },
		"runs":      func(m *monthRun) { m.env["NEW_MONTH_RUNS"] = "soon" },
		"new month": func(m *monthRun) { m.write("lib/state", "2026-12 0 1 0 1 a1\n2027-01 many\n") },
		"empty sum": func(m *monthRun) { m.write("lib/state", "") },
	} {
		t.Run(name, func(t *testing.T) {
			m := newMonthRun(t)
			m.want(0, 0, 0, false)
			m.want(500, 500, 1000, true)
			spoil(m)
			if _, err := m.run(500, 501); err == nil {
				t.Fatal("it went on")
			}
			if !m.has("etc/files-off.month") {
				t.Fatal("transfers are on again")
			}
		})
	}
}
