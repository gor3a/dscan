package toolchains

// providers is the detection registry. Each provider task appends its function.
var providers = []Provider{
	detectNvm,
	detectNDK,
	detectSystemImages,
	detectJetBrains,
	detectIOSRuntimes,
}

// ScanAll runs every provider, applies the keep-policy, then streams each
// resulting Version via onItem. cancel (may be nil) aborts between providers.
func ScanAll(goos, home string, onItem func(Version), cancel <-chan struct{}) {
	e := env{home: home, goos: goos, run: execRun, cancel: cancel}
	var all []Version
	for _, p := range providers {
		if canceled(cancel) {
			break
		}
		all = append(all, p(e)...)
	}
	all = applyKeepPolicy(all)
	for _, v := range all {
		onItem(v)
	}
}
