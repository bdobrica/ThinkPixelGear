package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

const maxSessionRecord = 16 << 10

var (
	savedSessionID         = regexp.MustCompile(`^s-[A-Z2-7]{26}$`)
	savedDigest            = regexp.MustCompile(`^[0-9a-f]{64}$`)
	errNoSavedSession      = errors.New("no matching saved ordinary session for this checkout")
	errSavedSessionStorage = errors.New("saved session storage is unavailable or lacks owner-only permissions")
	errSavedSessionFormat  = errors.New("saved session checkpoint is invalid or unsupported")
)

type savedBranch struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Parent   string `json:"parent,omitempty"`
	LastTurn string `json:"last_turn"`
}

func saveBranch(t codexThread) savedBranch {
	return savedBranch{t.ID, t.Provider, t.Parent, t.lastTurnID}
}

func (b savedBranch) valid() bool {
	return nativeTurnID.MatchString(b.ID) && nativeTurnID.MatchString(b.LastTurn) &&
		(b.Parent == "" || nativeTurnID.MatchString(b.Parent) && b.Parent != b.ID) &&
		historyIdentifier(b.Provider) == b.Provider && b.Provider != ""
}

type sessionRecord struct {
	Version          int                    `json:"version"`
	ID               string                 `json:"id"`
	Host             string                 `json:"host_scope"`
	Disclosure       string                 `json:"disclosure"`
	Access           string                 `json:"thread_access"`
	OriginalProvider string                 `json:"original_provider"`
	Active           savedBranch            `json:"active"`
	Independent      map[string]savedBranch `json:"independent,omitempty"`
	HasTask          bool                   `json:"has_task"`
	Resolution       taskResolution         `json:"resolution"`
	Pressure         taskPressure           `json:"task_pressure,omitzero"`
}

func (r sessionRecord) valid(id string) bool {
	if r.Version != 1 || r.ID != id || !savedSessionID.MatchString(id) ||
		!savedDigest.MatchString(r.Host) || !savedDigest.MatchString(r.Disclosure) || !savedDigest.MatchString(r.Access) ||
		r.OriginalProvider == "" || historyIdentifier(r.OriginalProvider) != r.OriginalProvider ||
		!r.Active.valid() || r.Resolution > openInvestigation || !r.Pressure.valid() ||
		!r.HasTask && (r.Resolution != resolutionUnknown || r.Pressure != (taskPressure{})) {
		return false
	}
	for provider, b := range r.Independent {
		if !b.valid() || b.Provider != provider || b.Parent != "" || b.ID == r.Active.ID {
			return false
		}
	}
	return true
}

type sessionCheckpoint struct {
	record sessionRecord
	path   string
	lock   *os.File
	// A checkpoint owns the lock until the ordinary App Server exits.
	published bool
}

func lockSessionCheckpoint(d disclosureCheck, id string, create bool) (*sessionCheckpoint, error) {
	if !savedSessionID.MatchString(id) {
		return nil, errNoSavedSession
	}
	base, checkout, err := checkoutState(d, "sessions")
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(base, checkout)
	for _, path := range []string{base, dir} {
		if err := checkHistoryDirectory(path, create); errors.Is(err, os.ErrNotExist) {
			return nil, errNoSavedSession
		} else if err != nil {
			return nil, errSavedSessionStorage
		}
	}
	path := filepath.Join(dir, id+".json")
	if !create {
		// Avoid creating locks for mistyped or other-checkout IDs.
		f, err := openHistoryFile(path, os.O_RDONLY)
		if errors.Is(err, os.ErrNotExist) {
			return nil, errNoSavedSession
		}
		if err != nil {
			return nil, errSavedSessionStorage
		}
		f.Close()
	}
	lock, err := lockHistory(path)
	if err != nil {
		return nil, errors.New("could not lock the saved session. Check whether it is open in another launcher")
	}
	c := &sessionCheckpoint{path: path, lock: lock}
	if !create {
		if err := c.read(id); err != nil {
			lock.Close()
			return nil, err
		}
	}
	return c, nil
}

func (c *sessionCheckpoint) read(id string) error {
	f, err := openHistoryFile(c.path, os.O_RDONLY)
	if err != nil {
		return errSavedSessionStorage
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSessionRecord+1))
	if err != nil {
		return errSavedSessionStorage
	}
	if len(data) > maxSessionRecord || json.Unmarshal(data, &c.record) != nil || !c.record.valid(id) {
		return errSavedSessionFormat
	}
	c.published = true
	return nil
}

func (c *sessionCheckpoint) save() error {
	data, err := json.Marshal(c.record)
	if err != nil || len(data)+1 > maxSessionRecord || !c.record.valid(c.record.ID) {
		return errSavedSessionFormat
	}
	if err := publishStateFile(c.path, func(f *os.File) error {
		_, err := f.Write(append(data, '\n'))
		return err
	}); err != nil {
		return errSavedSessionStorage
	}
	c.published = true
	return nil
}
