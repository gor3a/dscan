package toolchains

import (
	"strings"
	"testing"

	"github.com/gor3a/disk-scan/internal/rules"
)

func TestDetectIOSRuntimes(t *testing.T) {
	runtimesJSON := `{
      "iOS 18.3.1": {"identifier":"AAA-18","version":"18.3.1","state":"Ready","sizeBytes":8000000000,"runtimeIdentifier":"com.apple.CoreSimulator.SimRuntime.iOS-18-3"},
      "iOS 26.4":   {"identifier":"BBB-26","version":"26.4","state":"Ready","sizeBytes":7900000000,"runtimeIdentifier":"com.apple.CoreSimulator.SimRuntime.iOS-26-4"}
    }`
	devicesJSON := `{"devices":{"com.apple.CoreSimulator.SimRuntime.iOS-18-3":[{"isAvailable":true}],"com.apple.CoreSimulator.SimRuntime.iOS-26-4":[]}}`

	fakeRun := func(name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "runtime list") {
			return []byte(runtimesJSON), nil
		}
		return []byte(devicesJSON), nil
	}

	vs := detectIOSRuntimes(env{goos: "darwin", run: fakeRun})
	if len(vs) != 2 {
		t.Fatalf("want 2 runtimes, got %d: %+v", len(vs), vs)
	}
	byVer := map[string]Version{}
	for _, v := range vs {
		if v.Method != rules.Command || v.Path != "" || len(v.Command) == 0 {
			t.Errorf("iOS runtime must be command-managed: %+v", v)
		}
		if !strings.Contains(strings.Join(v.Command, " "), "simctl delete unavailable") {
			t.Errorf("command should chain orphan cleanup: %v", v.Command)
		}
		byVer[v.Version] = v
	}
	if !byVer["iOS 18.3.1"].InUse {
		t.Error("runtime with an available device should be in-use")
	}
	if byVer["iOS 26.4"].InUse {
		t.Error("device-less runtime not in-use at provider stage")
	}
	if byVer["iOS 18.3.1"].Bytes == 0 {
		t.Error("sizeBytes should be carried through")
	}
}

func TestDetectIOSRuntimesSkippedOffDarwin(t *testing.T) {
	called := false
	fakeRun := func(string, ...string) ([]byte, error) { called = true; return nil, nil }
	if vs := detectIOSRuntimes(env{goos: "linux", run: fakeRun}); vs != nil || called {
		t.Error("iOS provider must be a no-op off darwin")
	}
}
