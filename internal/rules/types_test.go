package rules

import "testing"

func TestToolchainsCategoryString(t *testing.T) {
	if Toolchains.String() != "Toolchains" {
		t.Errorf("Toolchains.String() = %q", Toolchains.String())
	}
}
