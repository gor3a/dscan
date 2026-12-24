// Package serve runs the dscan engine as a headless JSON loop over stdio, for
// the Electron GUI. One JSON object per line in each direction.
package serve

import (
	"path/filepath"

	"github.com/gor3a/disk-scan/internal/apps"
	"github.com/gor3a/disk-scan/internal/engine"
	"github.com/gor3a/disk-scan/internal/history"
	"github.com/gor3a/disk-scan/internal/rules"
)

// ItemDTO is the wire form of a rules.Item (string enums, stable id).
type ItemDTO struct {
	ID         string   `json:"id"`
	Path       string   `json:"path"`
	Label      string   `json:"label"`
	Bytes      int64    `json:"bytes"`
	Category   string   `json:"category"`
	Tier       string   `json:"tier"`   // SAFE|REVIEW|KEEP
	Method     string   `json:"method"` // remove|trash|command
	Source     string   `json:"source"` // catalog|heuristic
	Selectable bool     `json:"selectable"`
	Modified   int64    `json:"modified,omitempty"`
	Kind       string   `json:"kind,omitempty"`
	Project    string   `json:"project,omitempty"` // projects tab: project root the artifact belongs to
	Command    []string `json:"command,omitempty"`
}

// Request is a command from the GUI (main → sidecar stdin).
type Request struct {
	Cmd      string   `json:"cmd"`      // scan|map|clean|cleanPlan|trash|cancel|apps|appLeftovers|uninstall|history|historyClear
	Tab      string   `json:"tab"`      // cleanup|projects|map|apps: which tab the command targets
	Kind     string   `json:"kind"`     // scan: "caches" (default) | "projects"
	Root     string   `json:"root"`     // scan/map: folder to search
	Path     string   `json:"path"`     // trash: path to move to Trash
	Excludes []string `json:"excludes"` // any: the excluded folders, never scanned or deleted
	System   bool     `json:"system"`   // scan: include system dirs
	IDs      []string `json:"ids"`      // clean: which items
	DryRun   bool     `json:"dryRun"`   // clean: preview only
	Paths    []string `json:"paths"`    // uninstall: paths to move to Trash
	PlanID   string   `json:"planId"`   // cleanPlan: client id echoed on every plan event
}

// Event is an outbound message (sidecar → main stdout). Only the fields
// relevant to the event are populated; the rest are omitted.
type Event struct {
	Event       string           `json:"event"`
	Tab         string           `json:"tab,omitempty"` // routes the event to a GUI tab slice (empty = not tab-scoped)
	Disk        *diskInfo        `json:"disk,omitempty"`
	Item        *ItemDTO         `json:"item,omitempty"`
	Scanned     int              `json:"scanned,omitempty"`
	Phase       string           `json:"phase,omitempty"`
	Bytes       int64            `json:"bytes,omitempty"`
	Path        string           `json:"path,omitempty"`
	Reclaimable int64            `json:"reclaimable,omitempty"`
	Freed       int64            `json:"freed,omitempty"`
	Trashed     int64            `json:"trashed,omitempty"`
	Errors      []string         `json:"errors,omitempty"`
	Failed      []string         `json:"failed,omitempty"` // cleanResult: ids not removed
	Message     string           `json:"message,omitempty"`
	Node        *engine.Node     `json:"node,omitempty"` // tree: disk-map root
	App         *AppDTO          `json:"app,omitempty"`
	Host        *hostInfo        `json:"host,omitempty"`
	Leftovers   []leftoverDTO    `json:"leftovers,omitempty"`
	PlanID      string           `json:"planId,omitempty"`      // cleanPlan/cleanPlanDone: echoes Request.PlanID
	Stage       string           `json:"stage,omitempty"`       // cleanPlan: "items" | "git" | "procs"
	PlanItems   []planItem       `json:"planItems,omitempty"`   // cleanPlan items stage
	Missing     int              `json:"missing,omitempty"`     // cleanPlan items stage: ids not previewed
	Git         []gitState       `json:"git,omitempty"`         // cleanPlan git stage
	Procs       []procInfo       `json:"procs,omitempty"`       // cleanPlan procs stage
	Unavailable bool             `json:"unavailable,omitempty"` // cleanPlan procs stage: lsof could not run
	TimedOut    bool             `json:"timedOut,omitempty"`    // cleanPlan procs stage: the budget expired
	History     *history.Summary `json:"history,omitempty"`     // history: totals, recent cleans, regrowth
}

// planItem is one artifact in a cleanPlan preview.
type planItem struct {
	ID      string `json:"id"`
	Path    string `json:"path"`
	Bytes   int64  `json:"bytes"`
	Project string `json:"project"`
}

// gitState is one project's git status in a cleanPlan git stage.
type gitState struct {
	Project string `json:"project"`
	State   string `json:"state"` // dirty | clean | unknown
}

// procInfo is one process using files under a planned artifact.
type procInfo struct {
	PID    int    `json:"pid"`
	Name   string `json:"name"`
	FD     string `json:"fd"` // cwd | open
	ItemID string `json:"itemId"`
}

type diskInfo struct {
	Used  int64 `json:"used"`
	Free  int64 `json:"free"`
	Total int64 `json:"total"`
}

// AppDTO is the wire form of an apps.App.
type AppDTO struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	BundleID string `json:"bundleId"`
	Path     string `json:"path"`
	Bytes    int64  `json:"bytes"`
	Arch     string `json:"arch"` // intel|appleSilicon|universal|unknown
}

type hostInfo struct {
	Arch string `json:"arch"` // "appleSilicon" | "other"
}

type leftoverDTO struct {
	Path  string `json:"path"`
	Label string `json:"label"`
	Bytes int64  `json:"bytes"`
}

func appDTO(a apps.App) AppDTO {
	return AppDTO{
		ID:       a.Path,
		Name:     a.Name,
		BundleID: a.BundleID,
		Path:     a.Path,
		Bytes:    a.Bytes,
		Arch:     a.Arch.String(),
	}
}

// toLeftoverDTO maps a leftover to its wire form. Named distinctly from the
// leftoverDTO type (Go disallows a func + type sharing a name in one package).
func toLeftoverDTO(l apps.Leftover) leftoverDTO {
	return leftoverDTO{Path: l.Path, Label: filepath.Base(l.Path), Bytes: l.Bytes}
}

func itemID(it rules.Item) string {
	if it.Path != "" {
		return it.Path
	}
	return "cmd:" + it.Label
}

func methodString(m rules.CleanMethod) string {
	switch m {
	case rules.Trash:
		return "trash"
	case rules.Command:
		return "command"
	default:
		return "remove"
	}
}

func sourceString(s rules.Source) string {
	if s == rules.Heuristic {
		return "heuristic"
	}
	return "catalog"
}

// projectDTO maps an engine.Project to the wire form. node_modules is its own
// "Projects" category and is regenerable, so SAFE/remove.
func projectDTO(p engine.Project) ItemDTO {
	return ItemDTO{
		ID:         p.Path,
		Path:       p.Path,
		Label:      filepath.Base(p.Dir),
		Bytes:      p.Bytes,
		Category:   "Projects",
		Tier:       "SAFE",
		Method:     "remove",
		Source:     "heuristic",
		Selectable: true,
		Modified:   p.Modified,
		Kind:       p.Kind,
		Project:    p.Root,
	}
}

// ToDTO converts an engine item to its wire form.
func ToDTO(it rules.Item) ItemDTO {
	return ItemDTO{
		ID:         itemID(it),
		Path:       it.Path,
		Label:      it.Label,
		Bytes:      it.Bytes,
		Category:   it.Category.String(),
		Tier:       it.Tier.String(),
		Method:     methodString(it.EffectiveMethod()),
		Source:     sourceString(it.Source),
		Selectable: it.Selectable(),
		Command:    it.Command,
	}
}

// toolchainDTO maps a toolchains-derived rules.Item to the wire form, carrying
// the toolchain group name in Kind and the version string in Label. Command
// items (iOS runtimes) get id "cmd:"+Label and an empty Path via itemID.
func toolchainDTO(it rules.Item, toolchain string, modified int64) ItemDTO {
	return ItemDTO{
		ID:         itemID(it),
		Path:       it.Path,
		Label:      it.Label,
		Bytes:      it.Bytes,
		Category:   it.Category.String(),
		Tier:       it.Tier.String(),
		Method:     methodString(it.EffectiveMethod()),
		Source:     sourceString(it.Source),
		Selectable: it.Selectable(),
		Modified:   modified,
		Kind:       toolchain,
		Command:    it.Command,
	}
}
