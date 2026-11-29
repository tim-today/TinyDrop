package internal

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type DroppedChildSample struct {
	RelPath      string `json:"rel_path"`
	Size         int64  `json:"size"`
	LastModified int64  `json:"last_modified"`
}

type DroppedItemProbe struct {
	Index          int                  `json:"index"`
	Name           string               `json:"name"`
	IsDir          bool                 `json:"is_dir"`
	Size           int64                `json:"size"`
	LastModified   int64                `json:"last_modified"`
	SampleChildren []DroppedChildSample `json:"sample_children"`
}

// ResolveLocalDroppedPath attempts to locate the exact original disk path on the host machine
// for a browser-dragged file or folder so Zero-Copy mapping can be used without copying to TempDir.
func ResolveLocalDroppedPath(item DroppedItemProbe, tempDir string) string {
	name := strings.TrimSpace(item.Name)
	if name == "" || strings.ContainsAny(name, `/\`) {
		return ""
	}
	tempAbs, _ := filepath.Abs(tempDir)

	isExcluded := func(p string) bool {
		abs, err := filepath.Abs(p)
		if err != nil {
			return true
		}
		if tempAbs != "" && (abs == tempAbs || strings.HasPrefix(abs, tempAbs+string(os.PathSeparator))) {
			return true
		}
		if strings.Contains(abs, string(os.PathSeparator)+".Trash"+string(os.PathSeparator)) {
			return true
		}
		return false
	}

	// 1. Fast check common user directories (works on macOS, Windows, Linux)
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		commonDirs := []string{
			filepath.Join(home, "Desktop"),
			filepath.Join(home, "Downloads"),
			filepath.Join(home, "Documents"),
			filepath.Join(home, "Pictures"),
			filepath.Join(home, "Movies"),
			filepath.Join(home, "Music"),
			home,
		}
		for _, dir := range commonDirs {
			cand := filepath.Join(dir, name)
			if !isExcluded(cand) && matchDroppedCandidate(cand, item) {
				return cand
			}
		}
	}

	// 2. On macOS, use Spotlight (mdfind) with exact filename (+ size for files) for near-instant lookup anywhere in $HOME
	if runtime.GOOS == "darwin" {
		if found := resolveViaMacSpotlight(item, isExcluded); found != "" {
			return found
		}
	}

	return ""
}

func matchDroppedCandidate(path string, item DroppedItemProbe) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	if item.IsDir {
		if !info.IsDir() {
			return false
		}
		if len(item.SampleChildren) == 0 {
			// Empty folder: ensure directory is also empty (ignoring hidden dotfiles)
			entries, err := os.ReadDir(path)
			if err != nil {
				return false
			}
			for _, e := range entries {
				if !strings.HasPrefix(e.Name(), ".") {
					return false
				}
			}
			return true
		}
		for _, child := range item.SampleChildren {
			childPath := filepath.Join(path, filepath.FromSlash(child.RelPath))
			cInfo, err := os.Stat(childPath)
			if err != nil || cInfo.IsDir() {
				return false
			}
			if cInfo.Size() != child.Size {
				return false
			}
			if child.LastModified > 0 {
				diff := math.Abs(float64(cInfo.ModTime().UnixMilli() - child.LastModified))
				if diff > 3000 {
					return false
				}
			}
		}
		return true
	}

	// Regular file check: exact size + modification time within 3s tolerance
	if info.IsDir() {
		return false
	}
	if info.Size() != item.Size {
		return false
	}
	if item.LastModified > 0 {
		diff := math.Abs(float64(info.ModTime().UnixMilli() - item.LastModified))
		if diff > 3000 {
			return false
		}
	}
	return true
}

func escapeMdfindString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}

func resolveViaMacSpotlight(item DroppedItemProbe, isExcluded func(string) bool) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	escapedName := escapeMdfindString(item.Name)
	var query string
	if item.IsDir {
		query = fmt.Sprintf(`kMDItemFSName == "%s" && kMDItemContentType == "public.folder"`, escapedName)
	} else {
		query = fmt.Sprintf(`kMDItemFSName == "%s" && kMDItemFSSize == %d`, escapedName, item.Size)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 1800*time.Millisecond)
	defer cancel()

	cmd := exec.CommandContext(ctx, "mdfind", "-onlyin", home, query)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for _, line := range lines {
		cand := strings.TrimSpace(line)
		if cand == "" || isExcluded(cand) {
			continue
		}
		if matchDroppedCandidate(cand, item) {
			return cand
		}
	}
	return ""
}
