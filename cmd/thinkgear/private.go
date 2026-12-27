package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

const privateProvider = "thinkgear-local"
const privateWorkdir = "/work"

var nativeAgeRecipient = regexp.MustCompile(`^age1[023456789acdefghjklmnpqrstuvwxyz]{58}$`)

type privateProfile struct {
	model, effort     string
	models, recipient string
	checkout          string
}

type privateConversation struct {
	server   *appServer
	thread   codexThread
	settings modelSettings
	finish   func() (string, error)
}

func openPrivateConversation(server *appServer, profile privateProfile) (*privateConversation, error) {
	started, err := server.openThread("thread/start", map[string]any{
		"cwd": privateWorkdir, "ephemeral": true, "model": profile.model, "modelProvider": privateProvider,
		"approvalPolicy": "never", "sandbox": "danger-full-access", "config": map[string]any{"memories": separateThreadMemory()},
	})
	if err != nil {
		return nil, errors.New("offline Codex did not open an idle private thread")
	}
	thread := started.Thread
	if thread.Provider != privateProvider || started.Provider != privateProvider || thread.CWD != privateWorkdir ||
		started.CWD != privateWorkdir || thread.Parent != "" || thread.Ephemeral == nil || !*thread.Ephemeral ||
		!sameJSON(started.ApprovalPolicy, []byte(`"never"`)) ||
		!sameJSON(started.Sandbox, []byte(`{"type":"dangerFullAccess"}`)) {
		return nil, errors.New("offline Codex did not verify the private thread and its outer sandbox profile")
	}
	settings, err := server.readIdleSettings(thread)
	if err != nil || settings.model != profile.model || profile.effort != "" && settings.effort != profile.effort {
		return nil, errors.New("offline Codex did not verify the private model and effort")
	}
	return &privateConversation{server: server, thread: thread, settings: settings}, nil
}

func (p policy) privateProfile(path string, d disclosureCheck) (privateProfile, error) {
	if !slices.Contains(p.Router.Metrics, "privacy") {
		return privateProfile{}, errors.New("enable privacy in router.metrics")
	}
	if !d.allowsDecisionPolicy(path, p.source) {
		return privateProfile{}, errors.New("privacy requires a trusted configuration outside the checkout")
	}
	b := p.Models.Private
	if b.Provider != "ollama" || validateBinding(b) != nil {
		return privateProfile{}, errors.New("configure an installed Ollama binding in models.private")
	}
	if len(b.ReasoningLevels) > 0 && !slices.Contains(b.ReasoningLevels, b.DefaultReasoning) {
		return privateProfile{}, errors.New("configure a default effort in the private model's effort ladder")
	}
	if p.Privacy.OnExit != "" && p.Privacy.OnExit != "reset" {
		return privateProfile{}, errors.New("privacy.on_exit must be reset")
	}
	if !nativeAgeRecipient.MatchString(p.Privacy.ArchiveRecipient) {
		return privateProfile{}, errors.New("configure a native age public recipient in privacy.archive_recipient")
	}
	models := p.Privacy.OllamaModels
	if models == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return privateProfile{}, errors.New("could not locate the local Ollama model store")
		}
		models = filepath.Join(home, ".ollama", "models")
	}
	if !filepath.IsAbs(models) {
		return privateProfile{}, errors.New("privacy.ollama_models must be an absolute path")
	}
	models, err := filepath.EvalSymlinks(models)
	if err != nil {
		return privateProfile{}, errors.New("the local Ollama model store is unavailable")
	}
	for _, root := range d.roots {
		if rel, err := filepath.Rel(root, models); err == nil && filepath.IsLocal(rel) {
			return privateProfile{}, errors.New("the Ollama model store must be outside the checkout")
		}
	}
	checkout, err := filepath.EvalSymlinks(d.roots[len(d.roots)-1])
	if err != nil {
		return privateProfile{}, errors.New("could not locate the checkout for the private profile")
	}
	return privateProfile{model: b.ID, effort: b.DefaultReasoning, models: models, recipient: p.Privacy.ArchiveRecipient, checkout: checkout}, nil
}

func privateLockPath(d disclosureCheck) (string, error) {
	state := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(state) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", errors.New("could not locate private lock state")
		}
		state = filepath.Join(home, ".local", "state")
	}
	root, err := filepath.EvalSymlinks(d.roots[len(d.roots)-1])
	if err != nil {
		return "", errors.New("could not verify the checkout for the private lock")
	}
	return filepath.Join(state, "thinkgear", "privacy", fmt.Sprintf("%x.lock", sha256.Sum256([]byte(root)))), nil
}

func privateLockPresent(path string) (bool, error) {
	_, err := os.Lstat(path)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, os.ErrNotExist):
		return false, nil
	default:
		return true, errors.New("could not read private lock state")
	}
}

func verifyPrivateStateLocation(lock, checkout string) error {
	directory := filepath.Dir(lock)
	for parent := directory; ; parent = filepath.Dir(parent) {
		resolved, err := filepath.EvalSymlinks(parent)
		if err == nil {
			remainder, err := filepath.Rel(parent, directory)
			if err != nil {
				break
			}
			rel, err := filepath.Rel(checkout, filepath.Join(resolved, remainder))
			if err == nil && !filepath.IsLocal(rel) {
				return nil
			}
			break
		}
		if !errors.Is(err, os.ErrNotExist) || parent == filepath.Dir(parent) {
			break
		}
	}
	return errors.New("private lock and archive storage must be outside the checkout")
}

func runDoctor(path string, out io.Writer) error {
	p, err := readPolicy(path)
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return errors.New("could not verify the working directory")
	}
	d, err := newDisclosureCheck(cwd, p.Sharing.ProtectedPaths)
	if err != nil {
		return err
	}
	profile, err := p.privateProfile(path, d)
	if err == nil {
		var lock string
		lock, err = privateLockPath(d)
		if err == nil {
			err = verifyPrivateStateLocation(lock, profile.checkout)
		}
		if err == nil {
			err = checkPrivateRuntime(context.Background(), profile)
		}
	}
	if err != nil {
		return fmt.Errorf("private execution is unavailable: %w", err)
	}
	_, err = fmt.Fprintln(out, "Private profile available. Offline runtime, installed model, tools and encrypted storage checked.")
	return err
}
