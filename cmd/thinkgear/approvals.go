package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

type turnApproval struct {
	id           json.RawMessage
	number       int
	details      string
	accept, deny any
}

func (t *liveTurn) enqueueApproval(msg rpcMessage, itemID string) error {
	if t.approvalIndex(string(msg.ID)) >= 0 {
		return nil
	}
	approval, supported := describeApproval(msg, t.fileChanges[itemID])
	if !supported {
		if err := t.note("Codex requested an unsupported approval or interaction."); err != nil {
			return err
		}
		return t.server.unsupportedRequest(msg.ID)
	}
	if t.cancelRequested {
		return t.sendApproval(approval, approval.deny)
	}
	if approval.details == "" {
		if err := t.note("Codex approval declined. The request could not be displayed for one-time review."); err != nil {
			return err
		}
		return t.sendApproval(approval, approval.deny)
	}
	*t.approvalNumber = *t.approvalNumber + 1
	approval.number = *t.approvalNumber
	t.approvals = append(t.approvals, approval)
	if len(t.approvals) == 1 {
		return t.showApproval()
	}
	return nil
}

func describeApproval(msg rpcMessage, changes json.RawMessage) (turnApproval, bool) {
	approval := turnApproval{
		id: msg.ID, accept: map[string]string{"decision": "accept"},
		deny: map[string]string{"decision": "decline"},
	}
	var params struct {
		Reason      string            `json:"reason"`
		Cwd         string            `json:"cwd"`
		Environment string            `json:"environmentId"`
		Command     string            `json:"command"`
		Kind        string            `json:"kind"`
		Options     []json.RawMessage `json:"availableDecisions"`
		Extra       json.RawMessage   `json:"additionalPermissions"`
		Network     *struct {
			Host     string `json:"host"`
			Protocol string `json:"protocol"`
		} `json:"networkApprovalContext"`
		GrantRoot   string          `json:"grantRoot"`
		Permissions json.RawMessage `json:"permissions"`
	}
	if json.Unmarshal(msg.Params, &params) != nil {
		return approval, false
	}
	var details strings.Builder
	switch msg.Method {
	case "item/commandExecution/requestApproval":
		if params.Options != nil {
			has := func(decision string) bool {
				return slices.ContainsFunc(params.Options, func(raw json.RawMessage) bool {
					return string(raw) == decision
				})
			}
			if !has(`"decline"`) {
				approval.deny = nil
			}
			if !has(`"accept"`) {
				return approval, true
			}
		}
		switch {
		case params.Network != nil && params.Network.Host != "" && params.Network.Protocol != "":
			fmt.Fprintf(&details, "Network access to %q over %q", params.Network.Host, params.Network.Protocol)
		case params.Network == nil && (params.Kind == "" || params.Kind == "command") && params.Command != "" && params.Cwd != "":
			fmt.Fprintf(&details, "Run %q", params.Command)
		default:
			return approval, true
		}
		if len(params.Extra) != 0 && string(params.Extra) != "null" {
			fmt.Fprintf(&details, "\nAdditional permissions %s", terminalText(string(params.Extra)))
		}
	case "item/fileChange/requestApproval":
		var patch []struct {
			Path string `json:"path"`
			Diff string `json:"diff"`
			Kind struct {
				Type string `json:"type"`
				Move string `json:"move_path"`
			} `json:"kind"`
		}
		if params.GrantRoot != "" || json.Unmarshal(changes, &patch) != nil || len(patch) == 0 {
			return approval, true
		}
		fmt.Fprint(&details, "Apply file changes")
		for _, change := range patch {
			if change.Path == "" || !slices.Contains([]string{"add", "delete", "update"}, change.Kind.Type) {
				return approval, true
			}
			fmt.Fprintf(&details, "\n%s %q", change.Kind.Type, change.Path)
			if change.Kind.Move != "" {
				fmt.Fprintf(&details, " to %q", change.Kind.Move)
			}
			fmt.Fprintf(&details, "\n%s", terminalText(change.Diff))
		}
	case "item/permissions/requestApproval":
		approval.deny = map[string]any{"permissions": struct{}{}, "scope": "turn"}
		var permissions map[string]json.RawMessage
		if json.Unmarshal(params.Permissions, &permissions) != nil || len(permissions) == 0 {
			return approval, true
		}
		approval.accept = map[string]any{"permissions": permissions, "scope": "turn"}
		fmt.Fprintf(&details, "Grant permissions for this turn\n%s", terminalText(string(params.Permissions)))
	default:
		return approval, false
	}
	if params.Cwd != "" {
		fmt.Fprintf(&details, "\nWorking directory %q", params.Cwd)
	}
	if params.Environment != "" {
		fmt.Fprintf(&details, "\nEnvironment %q", params.Environment)
	}
	if params.Reason != "" {
		fmt.Fprintf(&details, "\nReason %q", params.Reason)
	}
	approval.details = details.String()
	return approval, true
}

func (t *liveTurn) sendApproval(approval turnApproval, result any) error {
	if result == nil {
		return t.server.unsupportedRequest(approval.id)
	}
	return t.server.write(map[string]any{"id": approval.id, "result": result})
}

func (t *liveTurn) approvalIndex(id string) int {
	return slices.IndexFunc(t.approvals, func(approval turnApproval) bool {
		return string(approval.id) == id
	})
}

func (t *liveTurn) resolveApproval(id string) error {
	index := t.approvalIndex(id)
	if index < 0 {
		return nil
	}
	t.approvals = slices.Delete(t.approvals, index, index+1)
	if index == 0 && len(t.approvals) != 0 && !t.cancelRequested {
		return t.showApproval()
	}
	return nil
}

func (t *liveTurn) showApproval() error {
	approval := t.approvals[0]
	return t.note(fmt.Sprintf("Codex approval %d\n%s\nEnter /approve %d, /decline %d or /cancel.",
		approval.number, approval.details, approval.number, approval.number))
}

func (t *liveTurn) answerApproval(line promptLine) error {
	approval := t.approvals[0]
	fields := strings.Fields(line.text)
	var result any
	switch {
	case !line.ok:
		result = approval.deny
	case len(fields) == 1 && fields[0] == "/cancel":
		t.cancelRequested = true
		return nil
	case len(fields) == 2 && fields[1] == fmt.Sprint(approval.number) && fields[0] == "/approve":
		result = approval.accept
	case len(fields) == 2 && fields[1] == fmt.Sprint(approval.number) && fields[0] == "/decline":
		result = approval.deny
	default:
		return t.showApproval()
	}
	if err := t.sendApproval(approval, result); err != nil {
		return err
	}
	return t.resolveApproval(string(approval.id))
}
