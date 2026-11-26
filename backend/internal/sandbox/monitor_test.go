package sandbox

import (
	"strings"
	"testing"
)

func TestParseBytes(t *testing.T) {
	cases := map[string]int64{
		"0B":     0,
		"512B":   512,
		"1.5kB":  1500,
		"1.5MiB": 1572864,
		"2GiB":   2 << 30,
		" 2MB ":  2_000_000,
	}
	for in, want := range cases {
		got, err := parseBytes(in)
		if err != nil || got != want {
			t.Errorf("parseBytes(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "MiB", "12XB", "--"} {
		if _, err := parseBytes(bad); err == nil {
			t.Errorf("parseBytes(%q) accepted", bad)
		}
	}
}

func TestParseStatsLine(t *testing.T) {
	line := "\x1b[2J\x1b[H" + `{"BlockIO":"0B / 0B","CPUPerc":"12.50%","Container":"x","MemUsage":"3.5MiB / 512MiB","PIDs":"7"}`
	mem, limit, pids, cpu, ok := parseStatsLine(line)
	if !ok || mem != 3670016 || limit != 512<<20 || pids != 7 || cpu != 12.5 {
		t.Fatalf("got mem=%d limit=%d pids=%d cpu=%v ok=%v", mem, limit, pids, cpu, ok)
	}
	for _, bad := range []string{"", "not json", `{"MemUsage":"--","PIDs":"1","CPUPerc":"1%"}`, `{"MemUsage":"1MiB / 2MiB","PIDs":"x","CPUPerc":"1%"}`} {
		if _, _, _, _, ok := parseStatsLine(bad); ok {
			t.Errorf("parseStatsLine(%q) accepted", bad)
		}
	}
}

func TestSamplerKeepsPeaks(t *testing.T) {
	s := &Sampler{done: make(chan struct{})}
	s.consume(strings.NewReader(strings.Join([]string{
		`{"CPUPerc":"5%","MemUsage":"10MiB / 512MiB","PIDs":"4"}`,
		`{"CPUPerc":"80%","MemUsage":"200MiB / 512MiB","PIDs":"9"}`,
		"garbage",
		`{"CPUPerc":"1%","MemUsage":"20MiB / 512MiB","PIDs":"3"}`,
	}, "\n")))
	r := s.rep
	if r.Samples != 3 || r.MemoryPeakBytes != 200<<20 || r.PIDsPeak != 9 || r.CPUPercentPeak != 80 || r.MemoryLimit != 512<<20 {
		t.Fatalf("report = %+v", r)
	}
}
