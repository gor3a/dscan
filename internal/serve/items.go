package serve

import (
	"github.com/gor3a/disk-scan/internal/engine"
	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/toolchains"
)

// ProjectItem maps a found build artifact to the engine item that clean acts on
// and to its wire form. The sidecar and the CLI both go through it, so an
// artifact has one classification everywhere: regenerable, hence SAFE and
// hard-deleted.
func ProjectItem(p engine.Project) (rules.Item, ItemDTO) {
	dto := projectDTO(p)
	it := rules.Item{Path: p.Path, Label: dto.Label, Bytes: p.Bytes, Tier: rules.Safe, Method: rules.Remove}
	return it, dto
}

// ToolchainItem maps an installed toolchain version to its engine item and wire
// form. A kept version (newest or in use) is KEEP and can never be selected;
// every other version is REVIEW, so nothing is ever cleaned without a person
// choosing it.
func ToolchainItem(v toolchains.Version) (rules.Item, ItemDTO) {
	tier := rules.Review
	if v.InUse {
		tier = rules.Keep
	}
	it := rules.Item{
		Path: v.Path, Label: v.Version, Bytes: v.Bytes,
		Category: rules.Toolchains, Tier: tier, Method: v.Method,
		Command: v.Command, Source: rules.Heuristic,
	}
	return it, toolchainDTO(it, v.Toolchain, v.Modified)
}
