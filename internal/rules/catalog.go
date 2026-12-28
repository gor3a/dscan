package rules

import (
	"path/filepath"
	"strings"
)

// Entry is a catalog rule. PathTemplate uses "~" for the home dir.
type Entry struct {
	PathTemplate string
	Label        string
	Category     Category
	Tier         Tier
	Method       CleanMethod
	Command      []string
	GuardProcess string // if non-empty and this process is running, entry is forced to Keep
}

// Expand resolves "~" to home.
// Returns "" for command-token templates that do not start with "~".
func (e Entry) Expand(home string) string {
	p := e.PathTemplate
	if !strings.HasPrefix(p, "~") {
		return ""
	}
	p = filepath.Join(home, strings.TrimPrefix(p, "~"))
	return p
}

func entry(tmpl, label string, cat Category, tier Tier) Entry {
	return Entry{PathTemplate: tmpl, Label: label, Category: cat, Tier: tier}
}

// guarded is entry() plus a GuardProcess: when that process is running the
// engine downgrades this entry to Keep (locked) for the duration.
func guarded(tmpl, label string, cat Category, tier Tier, proc string) Entry {
	return Entry{PathTemplate: tmpl, Label: label, Category: cat, Tier: tier, GuardProcess: proc}
}

func cmd(tmpl, label string, cat Category, c ...string) Entry {
	return Entry{PathTemplate: tmpl, Label: label, Category: cat, Tier: Safe, Method: Command, Command: c}
}

// shared cross-platform dependency/build caches (home-relative).
func sharedEntries() []Entry {
	return []Entry{
		entry("~/.npm", "npm cache", PackageStores, Safe),
		entry("~/.yarn/berry/cache", "Yarn berry cache", PackageStores, Safe),
		entry("~/.pnpm-store", "pnpm store", PackageStores, Safe),
		entry("~/.gradle/caches", "Gradle caches", PackageStores, Safe),
		entry("~/.m2/repository", "Maven repo", PackageStores, Safe),
		entry("~/.cargo/registry", "Cargo registry", PackageStores, Safe),
		entry("~/.cache/go-build", "Go build cache", Caches, Safe),
		entry("~/.bun/install/cache", "Bun cache", PackageStores, Safe),
		entry("~/.ssh", "SSH keys", AppData, Keep),
	}
}

// Catalog returns the classification rules for the given GOOS and home dir.
func Catalog(goos, home string) []Entry {
	out := sharedEntries()
	switch goos {
	case "darwin":
		out = append(out,
			entry("~/Library/Logs", "~/Library/Logs", Caches, Safe),
			guarded("~/Library/Developer/Xcode/DerivedData", "Xcode DerivedData", BuildArtifacts, Safe, "Xcode"),
			entry("~/Library/Developer/Xcode/iOS DeviceSupport", "iOS DeviceSupport", BuildArtifacts, Safe),
			entry("~/Library/Developer/CoreSimulator/Caches", "Simulator caches", Simulators, Safe),
			cmd("simctl:unavailable", "Delete unavailable simulators", Simulators, "xcrun", "simctl", "delete", "unavailable"),
			cmd("brew:cleanup", "Homebrew cleanup", PackageStores, "brew", "cleanup", "-s"),
			entry("~/Library/Application Support/Postman", "Postman collections", AppData, Keep),
			entry("~/Library/Group Containers/group.net.whatsapp.WhatsApp.shared", "WhatsApp data", AppData, Keep),
		)
	case "linux":
		out = append(out,
			entry("~/.cache/google-chrome/Default/Cache", "Chrome cache", Caches, Review),
			cmd("brew:cleanup", "Homebrew cleanup", PackageStores, "brew", "cleanup", "-s"),
			entry("~/.local/share/keyrings", "Keyrings", AppData, Keep),
		)
	}
	out = append(out, devCaches(goos)...)
	out = append(out, appCaches(goos)...)
	// home is accepted for symmetry/future use; entries are home-relative via Expand.
	_ = home
	return out
}

// devCaches are regenerable developer tool caches (SAFE, hard-delete). Path rows
// only — no permanent command purges. High-churn caches carry a GuardProcess.
// These are specific subdirs; the coarse ~/Library/Caches and ~/.cache sweeps
// were removed so nothing here double-counts under a broad parent row.
func devCaches(goos string) []Entry {
	switch goos {
	case "darwin":
		return []Entry{
			entry("~/Library/Developer/Xcode/watchOS DeviceSupport", "watchOS DeviceSupport", BuildArtifacts, Safe),
			entry("~/Library/Developer/Xcode/tvOS DeviceSupport", "tvOS DeviceSupport", BuildArtifacts, Safe),
			entry("~/Library/Developer/Xcode/Archives", "Xcode Archives", BuildArtifacts, Review),
			entry("~/Library/Caches/go-build", "Go build cache", Caches, Safe),
			entry("~/Library/Caches/Homebrew", "Homebrew cache", PackageStores, Safe),
			entry("~/Library/Caches/Yarn", "Yarn cache", PackageStores, Safe),
			entry("~/Library/Caches/CocoaPods", "CocoaPods cache", PackageStores, Safe),
			entry("~/Library/Caches/org.swift.swiftpm", "Swift PM cache", PackageStores, Safe),
			entry("~/Library/Caches/ms-playwright", "Playwright browsers", Caches, Safe),
			entry("~/Library/Caches/pip", "pip cache", PackageStores, Safe),
			entry("~/Library/Caches/uv", "uv cache", PackageStores, Safe),
			entry("~/.node-gyp", "node-gyp headers", Caches, Safe),
			entry("~/.cargo/git", "Cargo git cache", PackageStores, Safe),
		}
	case "linux":
		return []Entry{
			entry("~/.cache/ms-playwright", "Playwright browsers", Caches, Safe),
			entry("~/.cache/pip", "pip cache", PackageStores, Safe),
			entry("~/.cache/uv", "uv cache", PackageStores, Safe),
			entry("~/.node-gyp", "node-gyp headers", Caches, Safe),
			entry("~/.cargo/git", "Cargo git cache", PackageStores, Safe),
		}
	}
	return nil
}

// appCaches are third-party app caches (REVIEW, Trash — recoverable). Browser
// entries target cache sub-dirs only, never a profile root or cookies/history.
func appCaches(goos string) []Entry {
	switch goos {
	case "darwin":
		c := func(id, label string) Entry {
			return entry("~/Library/Caches/"+id, label, Caches, Review)
		}
		chrome := "~/Library/Application Support/Google/Chrome/Default/"
		return []Entry{
			c("com.spotify.client", "Spotify cache"),
			c("com.tinyspeck.slackmacgap", "Slack cache"),
			c("com.microsoft.teams2", "Teams cache"),
			c("us.zoom.xos", "Zoom cache"),
			c("com.hnc.Discord", "Discord cache"),
			c("com.figma.Desktop", "Figma cache"),
			c("md.obsidian", "Obsidian cache"),
			c("notion.id", "Notion cache"),
			c("com.anthropic.claudefordesktop", "Claude cache"),
			c("com.openai.chat", "ChatGPT cache"),
			entry("~/Library/Caches/Google/Chrome", "Chrome disk cache", Caches, Review),
			entry(chrome+"Code Cache", "Chrome code cache", Caches, Review),
			entry(chrome+"GPUCache", "Chrome GPU cache", Caches, Review),
			entry(chrome+"Service Worker/CacheStorage", "Chrome service-worker cache", Caches, Review),
		}
	case "linux":
		c := func(name, label string) Entry {
			return entry("~/.cache/"+name, label, Caches, Review)
		}
		return []Entry{
			c("spotify", "Spotify cache"),
			c("Slack", "Slack cache"),
			c("discord", "Discord cache"),
			c("obsidian", "Obsidian cache"),
		}
	}
	return nil
}

// ClassifyHeuristic classifies a path discovered by the heuristic walk that the
// catalog did not already cover. Default: user data, treated as a large file.
func ClassifyHeuristic(path string) Item {
	return Item{
		Path:     path,
		Label:    path,
		Category: LargeFiles,
		Tier:     Review,
		Source:   Heuristic,
	}
}
