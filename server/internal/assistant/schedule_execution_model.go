package assistant

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// A local alias on another computer is a different provider, even when its name matches Main chat's.
// Resolve inheritance before applying task overrides; an explicit task choice is never substituted.
func (s *Service) taskModelBaseline(ctx context.Context, machine string) (ModelBinding, error) {
	b, err := s.resolveModel(ctx, "assistant")
	if err != nil || machine == "" || machine == s.settings(ctx).MachineID {
		return b, err
	}
	name := strings.TrimPrefix(b.Provider, "launcher.")
	if managed, ok := s.managedNamed(ctx, name); ok && s.usableOn(ctx, managed, machine) {
		return b, nil // a managed provider retains its identity across computers in its scope
	}
	local := ModelBinding{Provider: b.Provider}
	r := s.mainChatFitState(ctx, machine, name, false)
	wait, fallbacks := s.launcherRecovery(ctx, machine, name)
	// A task view can use today's fallback as soon as discovery answers (#22219).
	recovered := r.fit == mainChatGone && r.transient && wait > 0 && taskViewMemoFrom(ctx) == nil
	if recovered {
		r = s.waitMainChatLauncher(ctx, machine, name, wait)
	}
	if ctx.Err() != nil {
		return local, ctx.Err()
	}
	if r.fit == mainChatFits {
		return local, nil
	}
	if !recovered && r.launchers == nil && r.discoveryErr == nil {
		// A managed provider outside this machine's scope has no picker snapshot and is not a transient shell miss.
		r.launchers, r.discoveryErr = s.assistantLaunchers(ctx, machine)
	}
	if r.discoveryErr != nil {
		return local, nil // unknown discovery is not proof that an exact launcher is absent
	}
	d, _ := s.device(ctx, machine)
	kind := s.mainChatLauncherKind(ctx, s.settings(ctx).MachineID, name)
	if replacement := s.mainChatInstead(ctx, d, name, kind, r.launchers, fallbacks); replacement != "" {
		local.Provider = launcherProvider(replacement)
		return local, nil
	}
	// An inherited launcher is still the user's resolved backend. Never replace it with an arbitrary local default;
	// normal validation reports the authoritative unavailable configuration when no explicit substitute fits.
	return local, nil
}

// recoverTaskLauncher applies Main chat's launcher recovery to an admitted task on the assistant's own computer.
// Keep the inherited binding if its launcher returns. A configured substitute runs with its own defaults;
// otherwise normal task validation still decides whether the original binding can run.
func (s *Service) recoverTaskLauncher(ctx context.Context, machine string, b ModelBinding) (ModelBinding, error) {
	name := strings.TrimPrefix(b.Provider, "launcher.")
	r := s.mainChatFitState(ctx, machine, name, false)
	if r.fit == mainChatFits && !r.verified && r.discoveryErr == nil {
		// Unlike a conversation turn, a task treats a successfully read catalog without the launcher as absence.
		if picker, fits, known := s.taskLauncherCatalog(ctx, machine, name); known && !slices.ContainsFunc(picker, func(l ConfiguredLauncher) bool { return l.Name == name }) {
			r = mainChatFitResult{fit: mainChatGone, transient: true, launchers: fits}
		}
	}
	if r.fit != mainChatGone || r.discoveryErr != nil {
		return b, nil // present, refused for another reason, or unknown: normal validation decides
	}
	wait, fallbacks := s.launcherRecovery(ctx, machine, name)
	if deadline, ok := ctx.Deadline(); ok {
		// Leave time for launch validation and dispatch in the same run context.
		const dispatchReserve = 15 * time.Second
		wait = min(wait, time.Until(deadline)-dispatchReserve)
	}
	refresh := r.transient && wait > 0
	if refresh {
		r = s.waitMainChatLauncher(ctx, machine, name, wait)
	}
	if err := ctx.Err(); err != nil {
		return b, err
	}
	if r.fit != mainChatGone || r.discoveryErr != nil {
		return b, nil
	}
	if !refresh && r.launchers == nil {
		r.launchers, r.discoveryErr = s.assistantLaunchers(ctx, machine)
		if r.discoveryErr != nil {
			return b, nil
		}
	}
	d, _ := s.device(ctx, machine)
	kind := s.mainChatLauncherKind(ctx, machine, name)
	if replacement := s.mainChatInstead(ctx, d, name, kind, r.launchers, fallbacks); replacement != "" {
		return ModelBinding{Provider: launcherProvider(replacement), PermissionMode: b.PermissionMode}, nil
	}
	return b, nil
}

type taskLauncherIdentity struct{ Agent, Source, BaseURL, Model string }

// Compare the binding even when the selected computer cannot report a launcher identity.
func (s *Service) taskExecutionFingerprints(ctx context.Context, machine string, b ModelBinding) (binding, observed string) {
	prefix := s.modelBindingFingerprint(ctx, b) + "\x00" + machine + "\x00"
	fingerprint := func(identity taskLauncherIdentity) string {
		raw, _ := json.Marshal(identity)
		sum := sha256.Sum256(append([]byte(prefix), raw...))
		return hex.EncodeToString(sum[:])
	}
	binding = fingerprint(taskLauncherIdentity{}) // also the digest older tasks stored when the catalog was unknown
	name := strings.TrimPrefix(b.Provider, "launcher.")
	if identity := s.taskObservedLauncher(ctx, machine, name); identity != nil {
		return binding, fingerprint(*identity)
	}
	return binding, ""
}

func (s *Service) taskObservedLauncher(ctx context.Context, machine, name string) *taskLauncherIdentity {
	if memo := taskViewMemoFrom(ctx); memo != nil {
		return memo.identities.read(taskViewLauncherKey{machine, name}, func() *taskLauncherIdentity {
			return s.readTaskObservedLauncher(ctx, machine, name)
		})
	}
	return s.readTaskObservedLauncher(ctx, machine, name)
}

func (s *Service) readTaskObservedLauncher(ctx context.Context, machine, name string) *taskLauncherIdentity {
	if list, known := s.launchersHere(withUnhidden(ctx, name), machine); known {
		for _, l := range list {
			if l.Name == name {
				return &taskLauncherIdentity{Agent: l.Agent, Source: proto.CanonicalLauncherSource(l.Source), BaseURL: l.BaseURL, Model: l.Model}
			}
		}
	}
	return nil
}
