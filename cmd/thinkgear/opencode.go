package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

//go:embed plugins/thinkpixelgear.ts
var openCodePlugin []byte

const (
	openCodePluginName = "index.ts"
	openCodeReportName = ".thinkpixelgear-capabilities"
	maxOpenCodeReport  = 768 << 10
)

func openCodePluginDir() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return "", errors.New("could not locate the OpenCode user config directory")
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "opencode", "plugins", "thinkpixelgear"), nil
}

func checkOpenCodePluginDir(dir string) error {
	for _, path := range []string{filepath.Dir(filepath.Dir(dir)), filepath.Dir(dir), dir} {
		if err := checkOwnedDirectory(path, false); err != nil {
			return err
		}
	}
	return nil
}

func configureOpenCodePlugin(out io.Writer, install bool) error {
	dir, err := openCodePluginDir()
	if err != nil {
		return err
	}
	if install {
		// Check each existing directory before creating anything beneath it.
		for _, path := range []string{filepath.Dir(filepath.Dir(dir)), filepath.Dir(dir), dir} {
			if err := checkOwnedDirectory(path, false); errors.Is(err, os.ErrNotExist) {
				if err := os.MkdirAll(path, 0700); err != nil {
					return err
				}
			} else if err != nil {
				return errors.New("OpenCode plugin directories must be owned and writable only by the current user")
			}
		}
	}
	if err := checkOpenCodePluginDir(dir); err != nil {
		if !install && errors.Is(err, os.ErrNotExist) {
			_, err := fmt.Fprintln(out, "ThinkPixelGear's OpenCode plugin is already absent.")
			return err
		}
		return errors.New("OpenCode plugin directories must be owned and writable only by the current user")
	}

	path := filepath.Join(dir, openCodePluginName)
	info, err := installedOpenCodePlugin(path)
	if errors.Is(err, os.ErrNotExist) {
		if !install {
			_, err := fmt.Fprintln(out, "ThinkPixelGear's OpenCode plugin is already absent.")
			return err
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		if len(entries) != 0 {
			return errors.New("the OpenCode plugin directory already contains user files")
		}
		if err := writeNewPolicy(path, openCodePlugin); err != nil {
			// A concurrent installation may have published the same file.
			if _, checkErr := installedOpenCodePlugin(path); checkErr != nil {
				return err
			}
		}
	} else if err != nil {
		return err
	} else if !install {
		current, err := installedOpenCodePlugin(path)
		if err != nil || !os.SameFile(info, current) {
			return errors.New("the OpenCode plugin changed during removal")
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		report := filepath.Join(dir, openCodeReportName)
		if _, err := readOpenCodeReport(dir); err == nil {
			if err := os.Remove(report); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		// Remove only an empty plugin directory. Leave neighboring files alone.
		_ = os.Remove(dir)
	}
	if install {
		_, err = fmt.Fprintln(out, "ThinkPixelGear OpenCode plugin installed at", path, "\nOpen or reload OpenCode V2, then run thinkgear doctor opencode.")
	} else {
		_, err = fmt.Fprintln(out, "ThinkPixelGear's OpenCode plugin was removed. Reload OpenCode to unload it.")
	}
	return err
}

func installedOpenCodePlugin(path string) (os.FileInfo, error) {
	f, err := openOwnedFile(path, os.O_RDONLY, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err != nil {
		return nil, errors.New("the OpenCode plugin path is occupied by a file ThinkPixelGear cannot manage")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(len(openCodePlugin))+1))
	if err != nil || !bytes.Equal(data, openCodePlugin) {
		return nil, errors.New("the OpenCode plugin has different contents. Review it before replacing or removing it")
	}
	return f.Stat()
}

type openCodeReport struct {
	Schema          int    `json:"schema"`
	Version         string `json:"version"`
	DefaultProvider string `json:"defaultProvider"`
	DefaultModel    string `json:"defaultModel"`
	PrimaryProvider string `json:"primaryProvider"`
	Hooks           struct {
		Prompt  string `json:"prompt"`
		Resolve string `json:"resolve"`
	} `json:"hooks"`
	Models           []openCodeModel `json:"models"`
	CatalogAvailable bool            `json:"catalogAvailable"`
	CatalogTruncated bool            `json:"catalogTruncated"`
}

type openCodeModel struct {
	Provider string   `json:"provider"`
	ID       string   `json:"id"`
	Variants []string `json:"variants"`
}

var openCodeID = regexp.MustCompile(`^[\w./:@+-]{1,120}$`)

func readOpenCodeReport(dir string) (openCodeReport, error) {
	var report openCodeReport
	f, err := openOwnedFile(filepath.Join(dir, openCodeReportName), os.O_RDONLY, true)
	if err != nil {
		return report, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxOpenCodeReport+1))
	if err != nil || len(data) > maxOpenCodeReport || json.Unmarshal(data, &report) != nil ||
		report.Schema != 1 || !openCodeID.MatchString(report.Version) ||
		(report.DefaultProvider != "" && !openCodeID.MatchString(report.DefaultProvider)) ||
		(report.DefaultModel != "" && !openCodeID.MatchString(report.DefaultModel)) ||
		(report.PrimaryProvider != "" && !openCodeID.MatchString(report.PrimaryProvider)) ||
		!validOpenCodeHook(report.Hooks.Prompt) || !validOpenCodeHook(report.Hooks.Resolve) ||
		len(report.Models) > 128 {
		return openCodeReport{}, errors.New("invalid OpenCode capability report")
	}
	for _, model := range report.Models {
		if !openCodeID.MatchString(model.Provider) || !openCodeID.MatchString(model.ID) ||
			len(model.Variants) > 32 || slices.ContainsFunc(model.Variants, func(id string) bool { return !openCodeID.MatchString(id) }) {
			return openCodeReport{}, errors.New("invalid OpenCode model catalog")
		}
	}
	return report, nil
}

func validOpenCodeHook(status string) bool {
	return status == "unavailable" || status == "registered" || status == "observed"
}

func printOpenCodeDoctor(out io.Writer) error {
	var report openCodeReport
	dir, err := openCodePluginDir()
	if err == nil {
		err = checkOpenCodePluginDir(dir)
	}
	if err == nil {
		_, err = installedOpenCodePlugin(filepath.Join(dir, openCodePluginName))
	}
	switch {
	case errors.Is(err, os.ErrNotExist):
		_, err := fmt.Fprintln(out, "OpenCode live and shadow compatibility unknown. Install the plugin with thinkgear install opencode.")
		return err
	case err != nil:
		_, err := fmt.Fprintln(out, "OpenCode live and shadow compatibility unknown. Check the user plugin directory and registration.")
		return err
	}
	report, err = readOpenCodeReport(dir)
	if err != nil {
		_, err := fmt.Fprintln(out, "OpenCode live and shadow compatibility unknown. Open or reload a local OpenCode V2 instance to collect its hook and model catalog report.")
		return err
	}
	return report.print(out)
}

func (r openCodeReport) print(out io.Writer) error {
	var text strings.Builder
	fmt.Fprintf(&text, "OpenCode %s (last plugin report)\n", r.Version)
	fmt.Fprintf(&text, "  Prompt hook: %s\n  Primary model resolver: %s\n", r.Hooks.Prompt, r.Hooks.Resolve)
	fmt.Fprintf(&text, "  Catalog default: %s / %s\n", valueOrUnknown(r.DefaultProvider), valueOrUnknown(r.DefaultModel))
	fmt.Fprintf(&text, "  Last primary provider: %s\n", valueOrUnknown(r.PrimaryProvider))
	if !r.CatalogAvailable {
		fmt.Fprintln(&text, "  Z.ai catalog: unavailable from the host")
	} else if len(r.Models) == 0 {
		fmt.Fprintln(&text, "  Z.ai models: none advertised")
	}
	hasPrimaryProvider := false
	for _, model := range r.Models {
		hasPrimaryProvider = hasPrimaryProvider || model.Provider == r.PrimaryProvider
		variants := strings.Join(model.Variants, ", ")
		if variants == "" {
			variants = "none advertised"
		}
		fmt.Fprintf(&text, "  %s / %s (variants: %s)\n", model.Provider, model.ID, variants)
	}
	if r.CatalogTruncated {
		fmt.Fprintln(&text, "  Catalog report reached its size limit.")
	}
	switch {
	case r.Hooks.Prompt == "unavailable":
		fmt.Fprintln(&text, "  Live and shadow compatibility unavailable. The prompt hook could not register.")
	case r.Hooks.Resolve == "unavailable":
		fmt.Fprintln(&text, "  Live compatibility unavailable. The resolver could not register.")
	case r.Hooks.Prompt != "observed" || r.Hooks.Resolve != "observed":
		fmt.Fprintln(&text, "  Live compatibility unverified. It requires an observed prompt and primary model resolution.")
	case !r.CatalogAvailable:
		fmt.Fprintln(&text, "  Live compatibility unverified. The host catalog is unavailable.")
	case !hasPrimaryProvider:
		fmt.Fprintln(&text, "  Live compatibility requires selecting a Z.ai provider with an advertised model.")
	default:
		fmt.Fprintln(&text, "  Live compatibility confirmed for the hook surface and observed Z.ai provider catalog.")
	}
	switch r.Hooks.Prompt {
	case "registered":
		fmt.Fprintln(&text, "  Shadow compatibility unverified until the host invokes the prompt hook.")
	case "observed":
		fmt.Fprintln(&text, "  Shadow compatibility confirmed for the prompt hook.")
	}
	fmt.Fprintln(&text, "  Adapter mode: diagnostics only. OpenCode privacy is unavailable.")
	_, err := io.WriteString(out, text.String())
	return err
}
