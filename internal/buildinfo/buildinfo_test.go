package buildinfo

import (
	"runtime/debug"
	"testing"
)

func TestFillFromSettingsKeepsLinkerValues(t *testing.T) {
	info := Info{Version: "v1.2.3", Commit: "abc"}
	fillFromSettings(&info, []debug.BuildSetting{
		{Key: "vcs.revision", Value: "def"},
		{Key: "vcs.time", Value: "2026-12-15T00:00:00Z"},
	})
	if info.Commit != "abc" {
		t.Errorf("commit = %q, want linker value abc", info.Commit)
	}
	if info.BuildTime != "2026-12-15T00:00:00Z" {
		t.Errorf("build time = %q, want the VCS time", info.BuildTime)
	}
}

func TestString(t *testing.T) {
	cases := []struct {
		info Info
		want string
	}{
		{Info{Version: "dev"}, "tootithr dev"},
		{Info{Version: "v1", Commit: "0123456789abcdef"}, "tootithr v1 (0123456789ab)"},
		{Info{Version: "v1", Commit: "abc", BuildTime: "t"}, "tootithr v1 (abc) built t"},
	}
	for _, c := range cases {
		if got := c.info.String(); got != c.want {
			t.Errorf("String() = %q, want %q", got, c.want)
		}
	}
}
