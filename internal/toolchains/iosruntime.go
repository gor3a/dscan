package toolchains

import (
	"encoding/json"

	"github.com/gor3a/disk-scan/internal/rules"
)

type iosRuntime struct {
	Identifier        string `json:"identifier"`        // UUID passed to `simctl runtime delete`
	Version           string `json:"version"`           // "18.3.1"
	State             string `json:"state"`             // "Ready"
	SizeBytes         int64  `json:"sizeBytes"`         // disk image size
	RuntimeIdentifier string `json:"runtimeIdentifier"` // keys the devices map
}

// detectIOSRuntimes lists installed simulator runtimes via `simctl runtime list
// --json`. Deletion is command-managed: `simctl runtime delete <id>` followed by
// `simctl delete unavailable` to clear the runtime's orphaned devices. A runtime
// that still owns an available device is marked in-use.
func detectIOSRuntimes(e env) []Version {
	if e.goos != "darwin" || e.run == nil {
		return nil
	}
	out, err := e.run("xcrun", "simctl", "runtime", "list", "--json")
	if err != nil {
		return nil
	}
	var runtimes map[string]iosRuntime
	if err := json.Unmarshal(out, &runtimes); err != nil {
		return nil
	}
	withDevices := iosRuntimesWithDevices(e)
	var vs []Version
	for _, r := range runtimes {
		if r.Identifier == "" {
			continue
		}
		vs = append(vs, Version{
			Toolchain: "iOS Simulator Runtimes",
			Version:   "iOS " + r.Version,
			Path:      "",
			Bytes:     r.SizeBytes,
			InUse:     withDevices[r.RuntimeIdentifier],
			Method:    rules.Command,
			Command: []string{"/bin/sh", "-c",
				"xcrun simctl runtime delete " + r.Identifier + " && xcrun simctl delete unavailable"},
		})
	}
	return vs
}

// iosRuntimesWithDevices returns the set of runtimeIdentifiers that still own at
// least one available simulator device.
func iosRuntimesWithDevices(e env) map[string]bool {
	out, err := e.run("xcrun", "simctl", "list", "devices", "--json")
	if err != nil {
		return nil
	}
	var payload struct {
		Devices map[string][]struct {
			IsAvailable bool `json:"isAvailable"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		return nil
	}
	res := map[string]bool{}
	for rt, devs := range payload.Devices {
		for _, d := range devs {
			if d.IsAvailable {
				res[rt] = true
				break
			}
		}
	}
	return res
}
