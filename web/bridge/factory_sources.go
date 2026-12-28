package bridge

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"strings"
	"unicode/utf8"
)

// A plan or a spec can be named as a file in the item's repository instead of
// being sent as text (spec 4 D1). This file is the one place that reads such a
// source: it fetches the ref into the repository's mirror, resolves it to a
// commit, reads the blob there, and answers the text together with the record
// of where it came from.
//
// The text is stored exactly as if it had been sent, so approval still binds the
// bytes; the record is information beside it, and it is not part of the approved
// identity (factoryApprovalHash is unchanged by its presence).
//
// Every refusal here names the source field and says what failed, in the
// bridge's own words: git's output travels as the cause, for the log, and is
// never part of what a client reads (plan 2, decision 2).

// factoryCloneSource answers a copy of one source record, so a draft and an
// approval made from it never share a pointer: nothing either one holds may be
// changed by the other.
func factoryCloneSource(s *FactorySource) *FactorySource {
	if s == nil {
		return nil
	}
	copied := *s
	return &copied
}

// factoryStoredDraft answers the draft a journal record stores: the request-only
// options that asked the bridge to read a source are dropped, because the text
// they named is in Plan and Spec by now and where it came from is in PlanFrom
// and SpecFrom. A request's own ref is never journalled, so a replayed draft is
// read as the text it became (decision 7).
func factoryStoredDraft(c FactoryCreate) FactoryCreate {
	c.PlanSource, c.SpecSource = nil, nil
	c.RefreshSources = false
	// A draft's picture uploads are a request option only: the bytes live in the
	// picture store and the draft keeps the descriptions in Pictures, so the
	// journal never carries a picture's bytes (pictures P1).
	c.PictureUploads = nil
	c.Pictures = factoryClonePictures(c.Pictures)
	// The brief is the draft's own, copied so a journal record and an answer
	// never share a value.
	c.Brief = factoryCloneBrief(c.Brief)
	// The submission a draft joins is kept as the item's own ref, which is what
	// every reader uses; the request's field is not journalled beside it, so a
	// stale id can never contradict the ref (spec 4 D5).
	c.SubmissionID = ""
	// A crew choice is the daemon's own note on the item, never part of the
	// draft: a draft read back from the journal carries none, so one in memory
	// drops it too.
	c.CrewChoice = nil
	// Which of the brief's decisions a person answered is the daemon's note on
	// the item, never part of the draft, so a draft read back from the journal
	// carries none.
	c.BriefAnswered = nil
	// The issue reference is copied so a journal record and an answer never
	// share a value.
	c.Issue = factoryCloneIssue(c.Issue)
	return c
}

// RefreshSources is factoryRefreshSources for a transport: it re-reads the
// sources one draft records at the refs they recorded, and answers the draft
// those reads produce beside what moved. It is asked of the service rather than
// declared on FactoryAPI, so a transport that only serves the journal routes —
// and every fake standing in for one — keeps implementing FactoryAPI unchanged.
func (a *factoryAPI) RefreshSources(ctx context.Context, current FactoryCreate) (FactoryCreate, []FactorySourceRefresh, error) {
	return a.factoryRefreshSources(ctx, current)
}

// factorySourceRefresher is the part of the factory service an update that asks
// for its sources to be refreshed needs.
type factorySourceRefresher interface {
	RefreshSources(context.Context, FactoryCreate) (FactoryCreate, []FactorySourceRefresh, error)
}

// factoryReadSources resolves every source a create, an update or a submission
// plan names into the text it holds. It is called before default resolution, so
// a request's sources are read from the repository the request names and never
// from a value resolution supplied.
//
// The request as sent — sources included — remains the replay identity, so a
// caller that retries is answered from the journal by what it sent, and not by
// text read on a later attempt (decision 1, D3).
func (a *factoryAPI) factoryReadSources(ctx context.Context, req FactoryCreate) (FactoryCreate, error) {
	if req.PlanSource == nil && req.SpecSource == nil {
		return req, nil
	}
	out := req
	if req.PlanSource != nil {
		text, from, err := a.factoryReadSource(ctx, req.Config, "plan", req.Plan, *req.PlanSource)
		if err != nil {
			return FactoryCreate{}, err
		}
		out.Plan, out.PlanFrom = text, from
	}
	if req.SpecSource != nil {
		text, from, err := a.factoryReadSource(ctx, req.Config, "spec", req.Spec, *req.SpecSource)
		if err != nil {
			return FactoryCreate{}, err
		}
		out.Spec, out.SpecFrom = text, from
	}
	return out, nil
}

// factoryRefreshSources re-reads every source the draft records, at the ref each
// recorded — the branch, not the commit that ref resolved to when it was read —
// and answers the draft with the text those reads produce.
//
// A field whose blob is unchanged is left alone: its text and its record stay
// exactly as they were, and it is not reported. Every field that moved is
// reported with the commit it recorded and the commit it reads now, so an update
// can say what changed (decision 5, D2).
func (a *factoryAPI) factoryRefreshSources(ctx context.Context, current FactoryCreate) (FactoryCreate, []FactorySourceRefresh, error) {
	out := current
	var refreshed []FactorySourceRefresh
	if from := current.PlanFrom; from != nil {
		text, next, err := a.factoryReadSource(ctx, current.Config, "plan", "",
			FactorySourceRef{Ref: from.Ref, Path: from.Path})
		if err != nil {
			return FactoryCreate{}, nil, err
		}
		if next.Blob != from.Blob {
			out.Plan, out.PlanFrom = text, next
			refreshed = append(refreshed, FactorySourceRefresh{Field: "plan", OldCommit: from.Commit, NewCommit: next.Commit})
		}
	}
	if from := current.SpecFrom; from != nil {
		text, next, err := a.factoryReadSource(ctx, current.Config, "spec", "",
			FactorySourceRef{Ref: from.Ref, Path: from.Path})
		if err != nil {
			return FactoryCreate{}, nil, err
		}
		if next.Blob != from.Blob {
			out.Spec, out.SpecFrom = text, next
			refreshed = append(refreshed, FactorySourceRefresh{Field: "spec", OldCommit: from.Commit, NewCommit: next.Commit})
		}
	}
	return out, refreshed, nil
}

// factoryMergeRefreshed folds a refreshed draft's plan and spec into the
// replacement an update states. A field the refreshed draft records a source for
// is the refresh's to fill, so an update that also sends that field's text or
// names a source for it is refused: the two would disagree about one field
// (decision 5).
//
// A field the draft records no source for is the update's own, and is left
// exactly as the update stated it.
func factoryMergeRefreshed(candidate, refreshed FactoryCreate) (FactoryCreate, error) {
	out := candidate
	for _, field := range []struct {
		name      string
		text      *string
		from      **FactorySource
		source    **FactorySourceRef
		refreshed *FactorySource
		freshText string
	}{
		{"plan", &out.Plan, &out.PlanFrom, &candidate.PlanSource, refreshed.PlanFrom, refreshed.Plan},
		{"spec", &out.Spec, &out.SpecFrom, &candidate.SpecSource, refreshed.SpecFrom, refreshed.Spec},
	} {
		if field.refreshed == nil {
			continue
		}
		if strings.TrimSpace(*field.text) != "" || *field.source != nil {
			return FactoryCreate{}, factoryInputRefusal(field.name,
				"refreshSources cannot be combined with "+field.name+" or "+field.name+"Source for the same field")
		}
		*field.text, *field.from = field.freshText, field.refreshed
	}
	return out, nil
}

// factoryReadSource reads one source: the file at the ref the request names, in
// the mirror of the repository its configuration names.
//
// inline is the text the same request sent for this field; a request that gives
// both the text and a source for one field is refused rather than preferring
// one.
func (a *factoryAPI) factoryReadSource(ctx context.Context, c FactoryConfig, field, inline string, src FactorySourceRef) (string, *FactorySource, error) {
	name := field + "Source"
	if strings.TrimSpace(inline) != "" {
		return "", nil, factoryInputRefusal(field, "give "+field+" or "+name+", not both")
	}
	rel, err := factorySourcePath(src.Path)
	if err != nil {
		return "", nil, factoryConfigRefusal(name, err.Error(), nil)
	}
	ref := strings.TrimSpace(src.Ref)
	if ref == "" {
		return "", nil, factoryInputRefusal(name, "the ref to read at is required")
	}
	if a.fleet == nil || a.fleet.ws == nil || a.fleet.git == nil {
		return "", nil, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	repo, ok := a.fleet.ws.Repo(c.RepoID)
	if !ok || repo.URL == "" {
		return "", nil, factoryConfigRefusal("config.repoId", "repository is not registered", nil)
	}
	cred, err := a.fleet.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef)
	if err != nil {
		// The credential's name and the backend's reason are host details, so
		// they are logged against the field and never returned.
		slog.Default().Warn("webbridge: factory source credential unavailable",
			"field", name, "ref", ref, "repo", repo.ID, "err", err)
		return "", nil, factoryConfigRefusal(name, "the repository's credential is unavailable", err)
	}
	mirror, err := a.fleet.git.EnsureMirrorCapped(ctx, a.fleet.stateDir, repo.URL, cred, a.fleet.limits.MaxCloneMB<<20)
	if err != nil {
		slog.Default().Warn("webbridge: factory source mirror unavailable",
			"field", name, "ref", ref, "repo", repo.ID, "err", err)
		return "", nil, factoryConfigRefusal(name, "the repository's mirror is unavailable", err)
	}
	// The mirror is created first (a source must not quietly do nothing the way
	// a base fetch does when there is no clone yet), and then the ref is fetched
	// under the mirror's lock when the mirror does not already hold it.
	if err := a.fleet.factoryFetchBranch(ctx, repo, mirror, ref, ref); err != nil {
		slog.Default().Warn("webbridge: factory source ref unavailable",
			"field", name, "ref", ref, "repo", repo.ID, "err", err)
		return "", nil, factoryConfigRefusal(name, factorySourceRefReason(ref), err)
	}
	commit, err := a.factorySourceCommit(ctx, mirror, ref)
	if err != nil {
		slog.Default().Warn("webbridge: factory source ref does not resolve",
			"field", name, "ref", ref, "repo", repo.ID, "err", err)
		return "", nil, factoryConfigRefusal(name, factorySourceRefReason(ref), err)
	}
	data, present, err := newFactoryGit(a.fleet).baseFileAt(ctx, mirror, commit, rel)
	if err != nil {
		slog.Default().Warn("webbridge: factory source blob unreadable",
			"field", name, "ref", ref, "path", rel, "repo", repo.ID, "err", err)
		return "", nil, factoryConfigRefusal(name, "the source file could not be read", err)
	}
	if !present {
		return "", nil, factoryConfigRefusal(name, fmt.Sprintf("%s is not in commit %s", rel, factorySeedShortSHA(commit)), nil)
	}
	if !utf8.Valid(data) {
		return "", nil, factoryConfigRefusal(name, "the file is not UTF-8 text", nil)
	}
	if len(data) > factoryImportLimit {
		return "", nil, factoryConfigRefusal(name, "plan and spec together exceed 1 MiB", nil)
	}
	blob, err := a.factorySourceBlob(ctx, mirror, commit, rel)
	if err != nil {
		slog.Default().Warn("webbridge: factory source blob id unreadable",
			"field", name, "ref", ref, "path", rel, "repo", repo.ID, "err", err)
		return "", nil, factoryConfigRefusal(name, "the source file could not be read", err)
	}
	return string(data), &FactorySource{Ref: ref, Path: rel, Commit: commit, Blob: blob}, nil
}

// factorySourceCommit resolves ref to the commit it names at the moment it is
// read. A branch is resolved through refs/heads/, so a tag of the same name
// cannot stand in for it.
func (a *factoryAPI) factorySourceCommit(ctx context.Context, mirror, ref string) (string, error) {
	rev := ref
	if !plannerCommitPattern.MatchString(ref) {
		rev = "refs/heads/" + ref
	}
	out, err := a.fleet.git.runCtx(ctx, mirror, Credential{}, "rev-parse", "--verify", rev+"^{commit}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// factorySourceBlob answers the blob id the source is recorded with: the object
// <commit>:<path> names, which changes exactly when the file's bytes do.
func (a *factoryAPI) factorySourceBlob(ctx context.Context, mirror, commit, rel string) (string, error) {
	out, err := a.fleet.git.runCtx(ctx, mirror, Credential{}, "rev-parse", "--verify", commit+":"+rel)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// factoryApprovalInput is one input a draft records: the field it fills and the
// record of where its text was read. A plan or a spec given as inline text
// records none, so it is no input at all.
type factoryApprovalInput struct {
	Field  string
	Source FactorySource
	// Text is the approved bytes of this input: the plan or spec text the
	// bridge read from Source at its commit. The seed writes exactly these,
	// because they are what the approval bound.
	Text string
}

// factoryApprovalInputs answers the inputs an approval records, plan first. They
// are what D5 makes the approval verify and the seed commit: text the bridge
// read at a commit, which a worker's clone may not hold.
func factoryApprovalInputs(plan, spec string, planFrom, specFrom *FactorySource) []factoryApprovalInput {
	out := make([]factoryApprovalInput, 0, 2)
	if planFrom != nil {
		out = append(out, factoryApprovalInput{Field: "plan", Source: *planFrom, Text: plan})
	}
	if specFrom != nil {
		out = append(out, factoryApprovalInput{Field: "spec", Source: *specFrom, Text: spec})
	}
	return out
}

// factoryDraftInputs is factoryApprovalInputs for the draft an approval would
// write: the same two fields, before they are bound.
func factoryDraftInputs(d FactoryCreate) []factoryApprovalInput {
	return factoryApprovalInputs(d.Plan, d.Spec, d.PlanFrom, d.SpecFrom)
}

// factoryApprovalInputChecker is the part of the factory service an approval
// needs when the inputs a draft records must be verified against the repository.
// It is asked of the service rather than declared on FactoryAPI, so a transport
// that only serves the journal routes — and every fake standing in for one —
// keeps implementing FactoryAPI unchanged.
type factoryApprovalInputChecker interface {
	CheckApprovalInputs(context.Context, FactoryItem) error
}

// CheckApprovalInputs is factoryCheckApprovalInputs for a transport.
func (a *factoryAPI) CheckApprovalInputs(ctx context.Context, item FactoryItem) error {
	return a.factoryCheckApprovalInputs(ctx, item.Draft)
}

// factoryCheckApprovalInputs refuses an approval whose recorded inputs the
// repository cannot supply (design D5). A draft's text was read at a commit when
// it was composed; by the time it is approved that commit may have been
// force-pushed away, pruned, or never fetched into this bridge's mirror at all.
// A worker starting from such an approval stops mid-run, far from anyone who can
// fix it, so the refusal belongs at the approval, naming the input and the
// commit that could not be read.
//
// An input that is where the draft says it is changes nothing: the approval is
// applied exactly as it always was.
func (a *factoryAPI) factoryCheckApprovalInputs(ctx context.Context, d FactoryCreate) error {
	inputs := factoryDraftInputs(d)
	if len(inputs) == 0 {
		return nil
	}
	if a.fleet == nil || a.fleet.ws == nil || a.fleet.git == nil {
		return fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	repo, ok := a.fleet.ws.Repo(d.Config.RepoID)
	if !ok || repo.URL == "" {
		return factoryConfigRefusal("config.repoId", "repository is not registered", nil)
	}
	cred, err := a.fleet.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef)
	if err != nil {
		slog.Default().Warn("webbridge: factory approval input credential unavailable",
			"repo", repo.ID, "err", err)
		return factoryConfigRefusal("config.repoId", "the repository's credential is unavailable", err)
	}
	mirror, err := a.fleet.git.EnsureMirrorCapped(ctx, a.fleet.stateDir, repo.URL, cred, a.fleet.limits.MaxCloneMB<<20)
	if err != nil {
		slog.Default().Warn("webbridge: factory approval input mirror unavailable",
			"repo", repo.ID, "err", err)
		return factoryConfigRefusal("config.repoId", "the repository's mirror is unavailable", err)
	}
	for _, input := range inputs {
		// The refusal names the field the draft stated, so the person reads
		// which of the two inputs to fix.
		name := input.Field + "Source"
		rel, err := factorySourcePath(input.Source.Path)
		if err != nil {
			return factoryConfigRefusal(name, err.Error(), nil)
		}
		commit := strings.TrimSpace(input.Source.Commit)
		if !plannerCommitPattern.MatchString(commit) {
			return factoryConfigRefusal(name, fmt.Sprintf("no commit is recorded for %s", rel), nil)
		}
		// The commit has to be fetchable, not merely known: a ref that moved on
		// leaves the recorded commit on no branch the mirror can reach.
		if err := a.fleet.factoryFetchBranch(ctx, repo, mirror, strings.TrimSpace(input.Source.Ref), commit); err != nil {
			slog.Default().Warn("webbridge: factory approval input commit unavailable",
				"field", name, "path", rel, "commit", commit, "repo", repo.ID, "err", err)
			return factoryConfigRefusal(name,
				fmt.Sprintf("%s at commit %s is not in the repository", rel, factorySeedShortSHA(commit)), err)
		}
		// A commit the mirror holds can still lack the file the draft named:
		// the record and the repository have to agree about both.
		_, present, err := newFactoryGit(a.fleet).baseFileAt(ctx, mirror, commit, rel)
		if err != nil {
			slog.Default().Warn("webbridge: factory approval input unreadable",
				"field", name, "path", rel, "commit", commit, "repo", repo.ID, "err", err)
			return factoryConfigRefusal(name,
				fmt.Sprintf("%s at commit %s could not be read", rel, factorySeedShortSHA(commit)), err)
		}
		if !present {
			return factoryConfigRefusal(name,
				fmt.Sprintf("%s is not in commit %s", rel, factorySeedShortSHA(commit)), nil)
		}
	}
	return nil
}

// factorySourceRefReason is what a client is told when a ref cannot be read: a
// branch names a branch, a full commit id names a commit.
func factorySourceRefReason(ref string) string {
	if plannerCommitPattern.MatchString(ref) {
		return fmt.Sprintf("%s is not in the repository", ref)
	}
	return fmt.Sprintf("the branch %s is not on the forge", ref)
}

// factorySourcePath cleans a source's path and refuses one that leaves the
// repository, which is the seed's rule (factoryInsideCheckout) applied to the
// repository's virtual root rather than a checkout.
//
// It is checked before git is asked anything, so a path that escapes the
// repository is refused by the bridge alone and never reaches the mirror.
func factorySourcePath(raw string) (string, error) {
	rel := path.Clean(strings.TrimSpace(raw))
	switch {
	case rel == "" || rel == ".":
		return "", fmt.Errorf("the path to read is required")
	case path.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, "../"):
		return "", fmt.Errorf("%s is not a path inside the repository", strings.TrimSpace(raw))
	case strings.ContainsRune(rel, 0):
		return "", fmt.Errorf("%s is not a path inside the repository", strings.TrimSpace(raw))
	}
	return rel, nil
}
