package main

import (
	"bytes"
	"crypto/sha256"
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
	"unicode/utf8"
)

//go:embed plugins/thinkpixelgear.ts
var openCodePlugin []byte

const (
	openCodePluginName    = "index.ts"
	openCodeReportName    = ".thinkpixelgear-capabilities"
	maxOpenCodeReport     = 768 << 10
	openCodeBinaryLine    = "const thinkgearBinary = "
	openCodePrivacyNotice = "OpenCode privacy is unavailable. Keep private input out of OpenCode.\n" +
		"The plugin leaves prompt delivery to OpenCode, including when it skips scoring."
	// Published source from GEAR-025. Only the exact old diagnostics plugin is managed.
	openCodeDiagnosticPluginHash = "2739ae1959d97432ba8b62a2554c2673517d03e56041707ee9daa31552cf1b18"
	// Published GEAR-026 bridge body, excluding the installer-generated path.
	openCodeShadowPluginHash = "3538e64e4d8ad03e59c116cf94ae19d3a32bf0109dc0fc921b24a5d1238dd0ca"
	// Published GEAR-027 routing bridge body.
	openCodeRoutingPluginHash = "9ecb3f3c1c12005bf1c0bb56e821b2d37e02d67a452918e6fb67d2beab1b9118"
	// Published GEAR-028 queue-aware bridge body.
	openCodeQueuePluginHash = "354d403fdd868f73696d07163f439e6887858d11019f333e9be10afd5dd49d83"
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
	var bundled []byte
	if install {
		bundled, err = renderOpenCodePlugin()
		if err != nil {
			return err
		}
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
	info, prior, err := installedOpenCodePlugin(path)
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
		if err := writeNewPolicy(path, bundled); err != nil {
			// A concurrent installation may have published the same file.
			if _, current, checkErr := installedOpenCodePlugin(path); checkErr != nil || !bytes.Equal(current, bundled) {
				return err
			}
		}
	} else if err != nil {
		return err
	} else if !install {
		current, _, err := installedOpenCodePlugin(path)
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
	} else if !bytes.Equal(prior, bundled) {
		if err := replacePolicy(path, prior, bundled); err != nil {
			return fmt.Errorf("replace the OpenCode plugin: %w", err)
		}
	}
	if install {
		_, err = fmt.Fprintf(out, "ThinkPixelGear OpenCode plugin installed at %s\n%s\nOpen or reload OpenCode V2, then run thinkgear doctor opencode.\n", path, openCodePrivacyNotice)
	} else {
		_, err = fmt.Fprintln(out, "ThinkPixelGear's OpenCode plugin was removed. Reload OpenCode to unload it.")
	}
	return err
}

func renderOpenCodePlugin() ([]byte, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil || !filepath.IsAbs(exe) || !utf8.ValidString(exe) {
		return nil, errors.New("could not locate the ThinkPixelGear executable")
	}
	path, err := json.Marshal(exe)
	if err != nil {
		return nil, err
	}
	prefix := openCodeBinaryLine + string(path) + "\n"
	_, body, _ := bytes.Cut(openCodePlugin, []byte("\n"))
	return append([]byte(prefix), body...), nil
}

func installedOpenCodePlugin(path string) (os.FileInfo, []byte, error) {
	f, err := openOwnedFile(path, os.O_RDONLY, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	if err != nil {
		return nil, nil, errors.New("the OpenCode plugin path is occupied by a file ThinkPixelGear cannot manage")
	}
	defer f.Close()
	limit := len(openCodePlugin) + (32 << 10)
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil || len(data) > limit || !managedOpenCodePlugin(data) {
		return nil, nil, errors.New("the OpenCode plugin has different contents. Review it before replacing or removing it")
	}
	info, err := f.Stat()
	return info, data, err
}

func managedOpenCodePlugin(data []byte) bool {
	if fmt.Sprintf("%x", sha256.Sum256(data)) == openCodeDiagnosticPluginHash {
		return true
	}
	line, body, ok := bytes.Cut(data, []byte("\n"))
	encoded, hasPath := bytes.CutPrefix(line, []byte(openCodeBinaryLine))
	_, bundledBody, _ := bytes.Cut(openCodePlugin, []byte("\n"))
	bodyHash := fmt.Sprintf("%x", sha256.Sum256(body))
	knownBody := bytes.Equal(body, bundledBody) || bodyHash == openCodeShadowPluginHash ||
		bodyHash == openCodeRoutingPluginHash || bodyHash == openCodeQueuePluginHash
	var exe string
	if !ok || !hasPath || !knownBody ||
		json.Unmarshal(encoded, &exe) != nil || !filepath.IsAbs(exe) {
		return false
	}
	canonical, err := json.Marshal(exe)
	return err == nil && bytes.Equal(canonical, encoded)
}

type openCodeReport struct {
	Schema          int                `json:"schema"`
	Version         string             `json:"version"`
	DefaultProvider string             `json:"defaultProvider"`
	DefaultModel    string             `json:"defaultModel"`
	PrimaryProvider string             `json:"primaryProvider"`
	AdmissionBridge bool               `json:"admissionBridge"`
	RoutingEligible bool               `json:"routingEligible"`
	LastOverride    *openCodeSelection `json:"lastOverride"`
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
	if s := report.LastOverride; s != nil && (!openCodeZaiProvider(s.ProviderID) || !openCodeID.MatchString(s.ID) ||
		(s.Variant != "" && !openCodeID.MatchString(s.Variant))) {
		return openCodeReport{}, errors.New("invalid OpenCode resolver selection")
	}
	return report, nil
}

func validOpenCodeHook(status string) bool {
	return status == "unavailable" || status == "registered" || status == "observed"
}

func printOpenCodeDoctor(out io.Writer) error {
	if _, err := fmt.Fprintln(out, openCodePrivacyNotice); err != nil {
		return err
	}
	var source []byte
	dir, err := openCodePluginDir()
	if err == nil {
		err = checkOpenCodePluginDir(dir)
	}
	if err == nil {
		_, source, err = installedOpenCodePlugin(filepath.Join(dir, openCodePluginName))
	}
	switch {
	case errors.Is(err, os.ErrNotExist):
		_, err := fmt.Fprintln(out, "OpenCode live and shadow compatibility unknown. Install the plugin with thinkgear install opencode.")
		return err
	case err != nil:
		_, err := fmt.Fprintln(out, "OpenCode live and shadow compatibility unknown. Check the user plugin directory and registration.")
		return err
	}
	report, err := readOpenCodeReport(dir)
	if err != nil {
		_, err := fmt.Fprintln(out, "OpenCode live and shadow compatibility unknown. Open or reload a local OpenCode V2 instance to collect its hook and model catalog report.")
		return err
	}
	return report.print(out, bytes.HasPrefix(source, []byte(openCodeBinaryLine)))
}

func (r openCodeReport) print(out io.Writer, bridgeInstalled bool) error {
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
	if bridgeInstalled {
		bridge := "unverified"
		if r.AdmissionBridge {
			bridge = "observed"
		}
		fmt.Fprintf(&text, "  Go admission bridge: %s\n", bridge)
		switch {
		case r.LastOverride != nil:
			fmt.Fprintln(&text, "  Adapter mode: same-provider routing observed in the primary resolver.")
			fmt.Fprintf(&text, "  Last resolver override: %s / %s (variant: %s)\n", r.LastOverride.ProviderID, r.LastOverride.ID, valueOrUnknown(r.LastOverride.Variant))
			fmt.Fprintln(&text, "  Verify the served model in OpenCode's assistant message.")
		case r.RoutingEligible:
			fmt.Fprintln(&text, "  Adapter mode: local shadow recommendations. No primary override has been observed for an eligible choice.")
		default:
			fmt.Fprintln(&text, "  Adapter mode: local shadow recommendations. No eligible routing choice has been observed.")
		}
	} else {
		fmt.Fprintln(&text, "  Adapter mode: diagnostics. Run thinkgear install opencode and reload to enable the admission bridge.")
	}
	_, err := io.WriteString(out, text.String())
	return err
}
