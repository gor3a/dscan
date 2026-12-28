package toolchains

import "testing"

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v20.19.4", "v20.5.1", 1},
		{"v20.5.1", "v20.19.4", -1},
		{"26.1.10909125", "25.1.8937393", 1},
		{"iOS 26.4", "iOS 18.3.1", 1},
		{"2024.3", "2024.1", 1},
		{"v18.20.3", "v18.20.3", 0},
	}
	for _, c := range cases {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("compareVersions(%q,%q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestApplyKeepPolicyMarksNewestPerToolchain(t *testing.T) {
	in := []Version{
		{Toolchain: "Android NDK", Version: "25.1.8937393"},
		{Toolchain: "Android NDK", Version: "28.2.13676358"},
		{Toolchain: "nvm (Node)", Version: "v18.20.3"},
		{Toolchain: "nvm (Node)", Version: "v20.19.4", InUse: true},
	}
	out := applyKeepPolicy(in)
	kept := map[string]bool{}
	for _, v := range out {
		if v.InUse {
			kept[v.Toolchain+" "+v.Version] = true
		}
	}
	if !kept["Android NDK 28.2.13676358"] {
		t.Error("newest NDK should be kept")
	}
	if kept["Android NDK 25.1.8937393"] {
		t.Error("older NDK should NOT be kept")
	}
	if !kept["nvm (Node) v20.19.4"] {
		t.Error("provider-marked in-use nvm should stay kept")
	}
	if !kept["nvm (Node) v18.20.3"] && false {
		// v18.20.3 is not newest and not in-use: must remain reclaimable
	}
	if kept["nvm (Node) v18.20.3"] {
		t.Error("non-newest, non-in-use nvm should be reclaimable")
	}
}

func TestCompareVersionsExported(t *testing.T) {
	if CompareVersions("v20.19.4", "v20.5.1") != 1 || CompareVersions("v18.0.0", "v20.0.0") != -1 || CompareVersions("1.2", "1.2") != 0 {
		t.Error("CompareVersions must order by numeric segments")
	}
}
