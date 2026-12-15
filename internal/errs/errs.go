// Package errs holds the structured errors every backbar command returns.
//
// Each error code has fixed properties, recorded once in Catalogue, so that an
// agent can decide what to do from the code alone: whether trying again may
// help, whether the agent can fix the cause itself, and whether a person has
// to approve or do the next step. A command never invents a code at the call
// site; it picks one from the catalogue and adds a message.
package errs

import (
	"errors"
	"fmt"
	"sort"
)

// Code names one kind of failure. The set is part of the output contract:
// a code may be added, but never renamed or removed within a schema version.
type Code string

const (
	Usage               Code = "USAGE"
	NotARepo            Code = "NOT_A_REPO"
	WrongRepoKind       Code = "WRONG_REPO_KIND"
	PrereqMissing       Code = "PREREQ_MISSING"
	ChecksFailed        Code = "CHECKS_FAILED"
	DoctorFailed        Code = "DOCTOR_FAILED"
	InventoryUnreadable Code = "INVENTORY_UNREADABLE"
	SSHAliasUnknown     Code = "SSH_ALIAS_UNKNOWN"
	SSHUnreachable      Code = "SSH_UNREACHABLE"
	RemoteUnexpected    Code = "REMOTE_UNEXPECTED"
	OriginUnreadable    Code = "ORIGIN_UNREADABLE"
	InitHandoffMissing  Code = "INIT_HANDOFF_MISSING"
	InitFailed          Code = "INIT_FAILED"
	InitTodo            Code = "INIT_TODO"
	InitPending         Code = "INIT_PENDING"
	EmptyRepo           Code = "EMPTY_REPO"
	DeployTimeout       Code = "DEPLOY_TIMEOUT"
	DeployFailed        Code = "DEPLOY_FAILED"
	DeployHeld          Code = "DEPLOY_HELD"
	CommitNotPushed     Code = "COMMIT_NOT_PUSHED"
	ReleaseUnverifiable Code = "RELEASE_UNVERIFIABLE"
	HostRefused         Code = "HOST_REFUSED"
	Internal            Code = "INTERNAL"
)

// Spec is the fixed description of a code.
type Spec struct {
	Code                  Code   `json:"code"`
	ExitCode              int    `json:"exit_code"`
	Retryable             bool   `json:"retryable"`
	AgentCanRemediate     bool   `json:"agent_can_remediate"`
	HumanApprovalRequired bool   `json:"human_approval_required"`
	Meaning               string `json:"meaning"`
}

// Exit codes. 0 is success.
const (
	ExitFinding   = 1 // a check, the doctor or init found something to fix
	ExitUsage     = 2 // the command was called wrongly
	ExitPending   = 3 // waiting on a person, or on a deploy
	ExitTransient = 4 // the network, the server or a timeout; try again later
	ExitInternal  = 5 // backbar itself, or a missing prerequisite
)

var catalogue = map[Code]Spec{
	Usage:               {Usage, ExitUsage, false, true, false, "The command, its arguments or its flags are wrong."},
	NotARepo:            {NotARepo, ExitUsage, false, true, false, "The directory is not inside a git repository."},
	WrongRepoKind:       {WrongRepoKind, ExitUsage, false, true, false, "The command does not apply to this kind of repository."},
	PrereqMissing:       {PrereqMissing, ExitInternal, false, false, true, "A tool the command needs is not installed; installing software on the owner's machine needs their approval."},
	ChecksFailed:        {ChecksFailed, ExitFinding, false, true, false, "One or more of the repository's own checks failed."},
	DoctorFailed:        {DoctorFailed, ExitFinding, false, false, true, "A prerequisite or a setting on this machine needs attention."},
	InventoryUnreadable: {InventoryUnreadable, ExitUsage, false, false, true, "The server repo's inventory does not name a host, so the admin alias is unknown."},
	SSHAliasUnknown:     {SSHAliasUnknown, ExitUsage, false, false, true, "The SSH alias is not configured on this machine. Ask the owner for the exact alias; never try others."},
	SSHUnreachable:      {SSHUnreachable, ExitTransient, true, false, false, "The server did not answer over SSH."},
	RemoteUnexpected:    {RemoteUnexpected, ExitTransient, true, false, false, "The server answered, but not in the form backbar expects."},
	OriginUnreadable:    {OriginUnreadable, ExitTransient, true, false, false, "The repository's origin could not be read."},
	InitHandoffMissing:  {InitHandoffMissing, ExitFinding, false, false, true, "The repository has no setup script to hand over to; its template or scaffold may need updating."},
	InitFailed:          {InitFailed, ExitFinding, false, true, false, "The repository's own setup script failed."},
	InitTodo:            {InitTodo, ExitPending, false, true, false, "The next setup item is marked todo by the repository."},
	InitPending:         {InitPending, ExitPending, false, false, true, "Setup has steps that only a person can do."},
	EmptyRepo:           {EmptyRepo, ExitPending, false, false, true, "The directory is empty; a person chooses the template and creates the repository."},
	DeployTimeout:       {DeployTimeout, ExitTransient, true, false, false, "The intended release was not serving before the time limit."},
	DeployFailed:        {DeployFailed, ExitFinding, false, true, true, "The server tried the deploy and it failed; a fix goes out as a new signed commit."},
	DeployHeld:          {DeployHeld, ExitPending, false, false, true, "The server holds this commit after a rollback; only an administrator can release the hold."},
	CommitNotPushed:     {CommitNotPushed, ExitPending, false, false, true, "The intended commit is not on the deploy branch; a release is pushed and signed by a person."},
	ReleaseUnverifiable: {ReleaseUnverifiable, ExitUsage, false, true, false, "Nothing backbar can read names the serving release (no X-Release header and no server repo)."},
	HostRefused:         {HostRefused, ExitFinding, false, false, true, "The Git host refused to read or change the repository, usually because the account does not administer it; a person with that right runs the command."},
	Internal:            {Internal, ExitInternal, false, false, false, "backbar failed unexpectedly."},
}

// Catalogue returns every code's spec, sorted by code.
func Catalogue() []Spec {
	out := make([]Spec, 0, len(catalogue))
	for _, s := range catalogue {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

// Lookup returns a code's spec.
func Lookup(c Code) (Spec, bool) {
	s, ok := catalogue[c]
	return s, ok
}

// Error is the structured error a command returns, and its JSON form.
type Error struct {
	Code                  Code   `json:"code"`
	Message               string `json:"message"`
	Retryable             bool   `json:"retryable"`
	AgentCanRemediate     bool   `json:"agent_can_remediate"`
	HumanApprovalRequired bool   `json:"human_approval_required"`
	Remediation           string `json:"remediation"`
	ExitCode              int    `json:"exit_code"`
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Message }

// New makes an error with the catalogue's properties for code.
func New(code Code, remediation, format string, args ...any) *Error {
	s, ok := catalogue[code]
	if !ok {
		s = catalogue[Internal]
	}
	return &Error{
		Code:                  s.Code,
		Message:               fmt.Sprintf(format, args...),
		Retryable:             s.Retryable,
		AgentCanRemediate:     s.AgentCanRemediate,
		HumanApprovalRequired: s.HumanApprovalRequired,
		Remediation:           remediation,
		ExitCode:              s.ExitCode,
	}
}

// From turns any error into a structured one; a plain error becomes INTERNAL.
func From(err error) *Error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return New(Internal, "Report this as a bug in backbar.", "%v", err)
}
