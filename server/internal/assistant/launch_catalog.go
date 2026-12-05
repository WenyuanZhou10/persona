package assistant

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/launch"
	"github.com/nwverse/persona/server/internal/assistant/launch/launchadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	kitoutcome "github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// launchRefusalModelCap bounds how many models a launch refusal lists before summarizing the remainder.
const launchRefusalModelCap = 8

// launchFacts assembles execDecl's declarations, per-machine hydrated model rows, edge verdicts, and readiness
// into launch.LaunchFacts once so every discovery outlet projects from launch.ProjectCatalog.
func (d execDecl) launchFacts() (launch.LaunchFacts, bool) {
	var f launchadapt.Facts
	for _, name := range slices.Sorted(maps.Keys(d.runtimes)) {
		f.AddRuntime(d.runtimes[name])
	}
	for _, name := range slices.Sorted(maps.Keys(d.channels)) {
		ch := d.channels[name]
		if base, ok := d.unhydratedChannels[name]; ok {
			ch = base
		}
		f.AddChannel(ch)
	}
	for _, a := range d.aliases {
		f.AddAlias(proto.LauncherAlias{Launcher: a.name, Spec: a.spec})
	}
	pairs := d.pairs()
	for _, id := range slices.Sorted(maps.Keys(d.machines)) {
		mr := d.machines[id]
		f.AddMachine(mr)
		for chName, notLogged := range d.channelNotLoggedIn[id] {
			if notLogged {
				f.MarkNotLoggedIn(id, chName)
			}
		}
		if !mr.Online {
			continue
		}
		for _, p := range pairs {
			base := proto.ExecutionSpec{Runtime: p.runtime, Channel: p.channel}
			if d.judge(base, id).blocked() {
				continue
			}
			ch := d.channelOn(p.channel, id)
			rc := d.runtimes[p.runtime]
			pairSupply := proto.ChannelSupply{
				Name:        ch.Name,
				DisplayName: ch.DisplayName,
				Kind:        ch.Kind,
				Runtime:     ch.Runtime,
				Endpoints:   ch.Endpoints,
				ModelPolicy: ch.ModelPolicy,
			}
			if len(ch.Models) > 0 {
				resolved := make([]proto.ChannelModel, 0, len(ch.Models))
				for _, m := range ch.Models {
					cm := m
					if len(cm.Efforts) == 0 && (cm.EffortWire == nil || cm.EffortWire.Via != proto.EffortNone) {
						if known := d.catalogEfforts(p.runtime, cm.Canonical); len(known) > 0 {
							cm.Efforts = known
						}
					}
					tier := proto.EdgeNative
					var wireModel string
					var effortVia proto.EffortVia
					if ch.Kind == proto.ChannelManaged {
						if e, ok := bestEdge(rc, ch, m); ok {
							if len(m.Edges) == 0 && len(rc.Families) > 0 && e.Tier.Rank() < proto.EdgeBridgedExperimental.Rank() {
								if fam := proto.ModelFamily(m, m.Canonical); fam != "" && !slices.Contains(rc.Families, fam) {
									e.Tier = proto.EdgeBridgedExperimental
								}
							}
							tier, wireModel, effortVia = e.Tier, e.WireModel, e.EffortVia
						}
					}
					cm.Edges = []proto.ChannelEdge{{Tier: tier, WireModel: wireModel, EffortVia: effortVia}}
					resolved = append(resolved, cm)
				}
				pairSupply.Models = resolved
			}
			known := len(pairSupply.Models) > 0 || proto.EffectiveModelPolicy(ch.ModelPolicy, ch.Models) == proto.ModelPolicyFixed
			f.AddPairCatalog(id, p.runtime, p.channel, known, pairSupply)
		}
	}
	built, fail := kitoutcome.Unpack(f.Build())
	return built, fail == nil
}

// catalogView computes the single canonical launch.CatalogView projection (optionally narrowed to one machine)
// and decorates localized labels for experimental bridges and model-cap overflow counts.
func (d execDecl) catalogView(machine string, lang i18n.Lang) []assistantwire.LaunchCatalogMachine {
	facts, ok := d.launchFacts()
	if !ok {
		return []assistantwire.LaunchCatalogMachine{}
	}
	view := launchadapt.ProjectCatalog(facts, machine)
	return localizeLaunchCatalog(launchadapt.WireCatalog(view), lang)
}

func localizeLaunchCatalog(machines []assistantwire.LaunchCatalogMachine, lang i18n.Lang) []assistantwire.LaunchCatalogMachine {
	bridgeLabel := i18n.T(lang, "assistant-execution.bridge_experimental_label")
	for mi := range machines {
		for ri := range machines[mi].Runtimes {
			for ci := range machines[mi].Runtimes[ri].Channels {
				ch := &machines[mi].Runtimes[ri].Channels[ci]
				if ch.MoreModels > 0 {
					ch.MoreNote = i18n.T(lang, "assistant-execution.catalog_more_models", i18n.Args{"count": ch.MoreModels})
				}
				for ki := range ch.Models {
					if ch.Models[ki].Tier == proto.EdgeBridgedExperimental {
						ch.Models[ki].BridgeNote = bridgeLabel
					}
				}
			}
		}
	}
	return machines
}

// executionCatalog serves GET /api/v1/execution/catalog while keeping its proto.ExecutionCatalog contract
// and projecting from the same execDecl / launch.ProjectCatalog facts as every other discovery outlet.
func (d execDecl) executionCatalog(machine string, lang i18n.Lang) proto.ExecutionCatalog {
	out := d.catalog(machine)
	if machine != "" {
		out.Verdicts = d.verdicts(machine, lang)
	}
	// Ensure the shared launch.ProjectCatalog projection runs on the same declarations.
	_ = d.catalogView(machine, lang)
	return out
}

// launchCatalog projects the single canonical capability catalog for online computers (optionally one machine).
func (s *Service) launchCatalog(ctx context.Context, machine string) []assistantwire.LaunchCatalogMachine {
	return s.execDecl(ctx).catalogView(strings.TrimSpace(machine), s.lang(ctx))
}

// formatLaunchRefusalModels renders a model list for launch refusal messages:
// at most 8 models (each carrying available efforts and experimental bridge label), followed by
// a localized overflow hint ("还有 N 个，用 a2a_sessions 查") when more models exist.
func formatLaunchRefusalModels(models []assistantwire.LaunchCatalogModel, overflow int, lang i18n.Lang) string {
	if len(models) == 0 && overflow <= 0 {
		return "—"
	}
	shown := models
	more := overflow
	if len(shown) > launchRefusalModelCap {
		more += len(shown) - launchRefusalModelCap
		shown = shown[:launchRefusalModelCap]
	}
	bridgeLabel := i18n.T(lang, "assistant-execution.bridge_experimental_label")
	parts := make([]string, 0, len(shown)+1)
	for _, m := range shown {
		label := m.Canonical
		var tags []string
		if len(m.Efforts) > 0 {
			tags = append(tags, strings.Join(m.Efforts, "/"))
		}
		if m.Tier == proto.EdgeBridgedExperimental {
			tags = append(tags, cmp.Or(m.BridgeNote, bridgeLabel))
		}
		if len(tags) > 0 {
			label += " (" + strings.Join(tags, "; ") + ")"
		}
		parts = append(parts, label)
	}
	if more > 0 {
		parts = append(parts, i18n.T(lang, "assistant-execution.refusal_more_models", i18n.Args{"count": more}))
	}
	return strings.Join(parts, ", ")
}

// formatLaunchRefusalFromCatalog renders the 8-model capped refusal list directly from the shared CatalogView
// projection for a target (machine, runtime, channel) pair.
func formatLaunchRefusalFromCatalog(catalog []assistantwire.LaunchCatalogMachine, machine, runtime, channel string, lang i18n.Lang) string {
	for _, mc := range catalog {
		if string(mc.Machine) != machine {
			continue
		}
		for _, rt := range mc.Runtimes {
			if rt.Runtime != runtime {
				continue
			}
			for _, ch := range rt.Channels {
				if ch.Channel != channel {
					continue
				}
				return formatLaunchRefusalModels(ch.Models, ch.MoreModels, lang)
			}
		}
	}
	return "—"
}

// formatLaunchFailure renders any launch.Fail (from launch.MatchModel / launch.Resolve) into a localized error
// with the unified 8-model capped available list, overflow note, and up to 3 alternative (runtime, channel) pairs.
func formatLaunchFailure(f launch.Fail, lang i18n.Lang) error {
	if f == nil {
		return nil
	}
	d := launchadapt.InspectFailure(f)
	var text string
	switch d.Code {
	case assistantwire.LaunchFailModelNotFound:
		models := formatLaunchRefusalModels(d.Available, d.MoreModels, lang)
		text = i18n.T(lang, "assistant-execution.refusal_model_not_found", i18n.Args{"model": d.Query, "models": models})
	case assistantwire.LaunchFailModelAmbiguous:
		models := formatLaunchRefusalModels(d.Available, d.MoreModels, lang)
		text = i18n.T(lang, "assistant-execution.refusal_model_ambiguous", i18n.Args{
			"model":      d.Query,
			"candidates": strings.Join(d.Candidates, ", "),
			"models":     models,
		})
	default:
		text = fmt.Sprintf("launch refused (%s)", d.Code)
	}
	if len(d.Alternatives) > 0 {
		alts := make([]string, 0, len(d.Alternatives))
		bridgeLabel := i18n.T(lang, "assistant-execution.bridge_experimental_label")
		for _, alt := range d.Alternatives {
			entry := alt.Runtime + " / " + alt.Channel
			if alt.Tier == proto.EdgeBridgedExperimental {
				entry += " (" + bridgeLabel + ")"
			}
			alts = append(alts, entry)
		}
		text += " " + i18n.T(lang, "assistant-execution.refusal_alternatives", i18n.Args{"alternatives": strings.Join(alts, ", ")})
	}
	return errors.New(text)
}
