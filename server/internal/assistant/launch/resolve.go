package launch

import (
	"cmp"
	"slices"

	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// NoticeKind names a non-blocking resolution notice recorded on ResolvedLaunch.
// The zero NoticeKind is unset.
type NoticeKind struct{ noticeKind uint8 }

// NoticeKindModelUnverified means the target catalog could not be read; the explicit model ID is sent as-is.
func NoticeKindModelUnverified() NoticeKind { return NoticeKind{noticeKind: 1} }

// NoticeKindDefaultModelReplaced means a default/preset model could not run here and was replaced with the pair default.
func NoticeKindDefaultModelReplaced() NoticeKind { return NoticeKind{noticeKind: 2} }

// NoticeKindDefaultEffortDropped means a default/preset effort is unsupported on this runtime/model and was dropped.
func NoticeKindDefaultEffortDropped() NoticeKind { return NoticeKind{noticeKind: 3} }

// NoticeKindDefaultSpeedDowngraded means a default/preset fast speed is unsupported here and was downgraded to standard.
func NoticeKindDefaultSpeedDowngraded() NoticeKind { return NoticeKind{noticeKind: 4} }

// NoticeKindCapabilityClamped means a default/preset capability exceeded the caller's ceiling and was clamped.
func NoticeKindCapabilityClamped() NoticeKind { return NoticeKind{noticeKind: 5} }

// NoticeKindBridgedExperimental means the resolved model runs over an experimental protocol bridge.
func NoticeKindBridgedExperimental() NoticeKind { return NoticeKind{noticeKind: 6} }

// NoticeKindVisitor is told which notice kind occurred.
type NoticeKindVisitor interface {
	VisitNoticeModelUnverified()
	VisitNoticeDefaultModelReplaced()
	VisitNoticeDefaultEffortDropped()
	VisitNoticeDefaultSpeedDowngraded()
	VisitNoticeCapabilityClamped()
	VisitNoticeBridgedExperimental()
}

// Accept tells v which notice kind k holds; the zero NoticeKind is a defect.
func (k NoticeKind) Accept(v NoticeKindVisitor) {
	switch k.noticeKind {
	case 1:
		v.VisitNoticeModelUnverified()
	case 2:
		v.VisitNoticeDefaultModelReplaced()
	case 3:
		v.VisitNoticeDefaultEffortDropped()
	case 4:
		v.VisitNoticeDefaultSpeedDowngraded()
	case 5:
		v.VisitNoticeCapabilityClamped()
	case 6:
		v.VisitNoticeBridgedExperimental()
	default:
		defect.Raise("launch.NoticeKind.Accept", "the zero NoticeKind")
	}
}

// ResolutionNotice is one non-blocking notice attached to a ResolvedLaunch.
// The zero ResolutionNotice is unset; only Resolve makes one.
type ResolutionNotice struct {
	kind          NoticeKind
	original      opt.Option[ModelQuery]
	replacement   opt.Option[ModelID]
	droppedEffort opt.Option[Effort]
}

// ResolutionNoticeVisitor is told the fields of one ResolutionNotice.
type ResolutionNoticeVisitor interface {
	VisitResolutionNotice(
		kind NoticeKind,
		original opt.Option[ModelQuery],
		replacement opt.Option[ModelID],
		droppedEffort opt.Option[Effort],
	)
}

// Accept tells v the notice details; the zero ResolutionNotice is a defect.
func (n ResolutionNotice) Accept(v ResolutionNoticeVisitor) {
	if n.kind == (NoticeKind{}) {
		defect.Raise("launch.ResolutionNotice.Accept", "the zero ResolutionNotice")
	}
	v.VisitResolutionNotice(n.kind, n.original, n.replacement, n.droppedEffort)
}

// DimensionSources records the winning provenance layer for each resolved launch dimension.
// The zero DimensionSources is unset.
type DimensionSources struct {
	runtime    Source
	channel    Source
	model      Source
	effort     Source
	speed      Source
	capability Source
}

// DimensionSourcesVisitor is told the provenance of all six resolved dimensions.
type DimensionSourcesVisitor interface {
	VisitExecutionSources(runtime, channel, model, effort Source)
	VisitControlSources(speed, capability Source)
}

// Accept tells v the provenance of each dimension; an unset DimensionSources is a defect.
func (s DimensionSources) Accept(v DimensionSourcesVisitor) {
	if s.runtime == (Source{}) {
		defect.Raise("launch.DimensionSources.Accept", "the zero DimensionSources")
	}
	v.VisitExecutionSources(s.runtime, s.channel, s.model, s.effort)
	v.VisitControlSources(s.speed, s.capability)
}

// ResolvedLaunch is the single immutable launch result shared by preview cards, persisted records, and node dispatch.
// The zero ResolvedLaunch is unset; only Resolve makes one.
type ResolvedLaunch struct {
	machine        agentref.MachineID
	spec           ExecSpec
	sources        DimensionSources
	wireModel      opt.Option[ModelID]
	wireEffort     opt.Option[Effort]
	folded         Folded
	tier           EdgeTier
	speed          Speed
	host           opt.Option[Host]
	workdir        opt.Option[WorkdirPath]
	branch         opt.Option[BranchName]
	capability     Capability
	outbound       Outbound
	planThen       opt.Option[Capability]
	legacyLauncher opt.Option[LauncherAlias]
	legacyMode     LegacyPermission
	parent         opt.Option[agentref.Ref]
	todo           opt.Option[TodoRef]
	preset         opt.Option[PresetName]
	notices        NoticeList
}

// ResolvedLaunchVisitor is told every resolved dimension, node parameter, custody link, and notice.
type ResolvedLaunchVisitor interface {
	VisitResolvedTarget(machine agentref.MachineID, spec ExecSpec, sources DimensionSources, preset opt.Option[PresetName])
	VisitResolvedWire(wireModel opt.Option[ModelID], wireEffort opt.Option[Effort], folded Folded, tier EdgeTier)
	VisitResolvedNodeOptions(speed Speed, host opt.Option[Host], workdir opt.Option[WorkdirPath], branch opt.Option[BranchName])
	VisitResolvedAuthority(capability Capability, outbound Outbound, planThen opt.Option[Capability], legacyMode LegacyPermission)
	VisitResolvedLinks(legacyLauncher opt.Option[LauncherAlias], parent opt.Option[agentref.Ref], todo opt.Option[TodoRef], notices NoticeList)
}

// Accept tells v the full resolved launch; the zero ResolvedLaunch is a defect.
func (r ResolvedLaunch) Accept(v ResolvedLaunchVisitor) {
	r.known("launch.ResolvedLaunch.Accept")
	v.VisitResolvedTarget(r.machine, r.spec, r.sources, r.preset)
	v.VisitResolvedWire(r.wireModel, r.wireEffort, r.folded, r.tier)
	v.VisitResolvedNodeOptions(r.speed, r.host, r.workdir, r.branch)
	v.VisitResolvedAuthority(r.capability, r.outbound, r.planThen, r.legacyMode)
	v.VisitResolvedLinks(r.legacyLauncher, r.parent, r.todo, r.notices)
}

// SameExplicitChoices reports whether r and other agree on every dimension that was explicitly chosen by the caller.
// Used when re-resolving a persisted launch after live facts change: an explicit drift must fail rather than silently change.
func (r ResolvedLaunch) SameExplicitChoices(other ResolvedLaunch) bool {
	r.known("launch.ResolvedLaunch.SameExplicitChoices")
	other.known("launch.ResolvedLaunch.SameExplicitChoices")
	if (r.sources.runtime.IsExplicit() || other.sources.runtime.IsExplicit()) && r.spec.runtime != other.spec.runtime {
		return false
	}
	if (r.sources.channel.IsExplicit() || other.sources.channel.IsExplicit()) && r.spec.channel != other.spec.channel {
		return false
	}
	if (r.sources.model.IsExplicit() || other.sources.model.IsExplicit()) && r.spec.model != other.spec.model {
		return false
	}
	if (r.sources.effort.IsExplicit() || other.sources.effort.IsExplicit()) && r.spec.effort != other.spec.effort {
		return false
	}
	if (r.sources.speed.IsExplicit() || other.sources.speed.IsExplicit()) && r.speed != other.speed {
		return false
	}
	if (r.sources.capability.IsExplicit() || other.sources.capability.IsExplicit()) && r.capability != other.capability {
		return false
	}
	return true
}

func (r ResolvedLaunch) known(op string) {
	var noMachine agentref.MachineID
	if r.machine == noMachine {
		defect.Raise(op, "the zero ResolvedLaunch")
	}
}

// --- Internal resolution structs (all fields are domain types; zero primitive fields) ---

type sourcedRuntime struct {
	val opt.Option[RuntimeName]
	src Source
}

type sourcedChannel struct {
	val opt.Option[ChannelName]
	src Source
}

type sourcedModel struct {
	val opt.Option[ModelQuery]
	src Source
}

type sourcedEffort struct {
	val opt.Option[Effort]
	src Source
}

type sourcedSpeed struct {
	val opt.Option[Speed]
	src Source
}

type sourcedCapability struct {
	val opt.Option[Capability]
	src Source
}

type sourcedLauncher struct {
	val opt.Option[LauncherAlias]
	src Source
}

type mergedDraft struct {
	placement  PlacementSpec
	workdir    opt.Option[WorkdirPath]
	branch     opt.Option[BranchName]
	host       opt.Option[Host]
	runtime    sourcedRuntime
	channel    sourcedChannel
	launcher   sourcedLauncher
	model      sourcedModel
	effort     sourcedEffort
	speed      sourcedSpeed
	capability sourcedCapability
	preset     opt.Option[PresetName]
}

type pairCandidate struct {
	runtime RuntimeName
	channel ChannelName
	tier    EdgeTier
	rank    Count
}

type machineCandidate struct {
	machine MachineFact
	rank    Count
}

// Resolve is the single pure, IO-free launch resolver:
//  1. Merges defaults in strict precedence: Explicit > Preset > SpaceDefault > ModelConfig > LauncherDefault.
//  2. Resolves placement once (explicit machine, pool, or flexible).
//  3. Resolves (runtime, channel) on the selected computer against live readiness and protocol compatibility.
//  4. Matches the model via MatchModel (explicit models are never silently replaced or degraded).
//  5. Validates thinking effort and folds suffix wire models when required.
//  6. Validates execution speed.
//  7. Enforces capability ceiling, outbound inheritance, planThen clamp, and readonly enforcement.
//  8. Emits ResolvedLaunch carrying both new-node and legacy-node parameters plus any non-blocking notices.
func Resolve(draft LaunchDraft, facts LaunchFacts) (out outcome.Of[ResolvedLaunch, Fail]) {
	if facts.caller.ceiling == (Capability{}) {
		return out.Err(invalidOne("launch.facts.no_caller", "caller"))
	}

	// Step 1: Merge defaults in strict precedence order.
	merged, mergeFail := mergeLayers(draft, facts)
	if mergeFail != nil {
		return out.Err(mergeFail)
	}

	// Step 2: Resolve placement once.
	machine, placeFail := resolvePlacement(merged, facts)
	if placeFail != nil {
		return out.Err(placeFail)
	}

	var notices []ResolutionNotice

	// Step 3: Resolve (runtime, channel) on machine.
	rtDecl, chDecl, rtSrc, chSrc, pairFail := resolveRuntimeChannel(machine, merged, facts)
	if pairFail != nil {
		return out.Err(pairFail)
	}

	// Step 4: Match model via MatchModel.
	candidates := buildPairCandidates(machine, rtDecl, chDecl, merged.model.val, facts)
	var finalCanonical opt.Option[ModelID]
	var finalWireModel opt.Option[ModelID]
	finalTier := EdgeTierNative()
	finalEffortWire := rtDecl.effortVia
	var modelEfforts EffortList
	modelSrc := merged.model.src
	resolvedEffort := merged.effort.val
	effortSrc := merged.effort.src

	if !merged.model.val.IsNone() {
		query := unwrapModelQuery(merged.model.val)
		explicitEff := opt.None[Effort]()
		if !resolvedEffort.IsNone() && effortSrc.IsExplicit() {
			explicitEff = resolvedEffort
		}
		matched, matchErr := outcome.Unpack(MatchModel(query, explicitEff, candidates))
		if matchErr != nil {
			if modelSrc.IsExplicit() {
				return out.Err(matchErr)
			}
			// Non-explicit default model cannot run on this machine/pair: replace with pair default and record notice.
			fbModel, fbWire, fbTier, fbEfforts, fbEffWire, hasFB := fallbackPairModel(candidates, chDecl)
			if hasFB {
				finalCanonical = opt.Some(fbModel)
				finalWireModel = opt.Some(fbWire)
				finalTier = fbTier
				modelEfforts = fbEfforts
				if fbEffWire != (EffortWire{}) {
					finalEffortWire = fbEffWire
				}
				modelSrc = SourceLauncherDefault()
				notices = append(notices, ResolutionNotice{
					kind:        NoticeKindDefaultModelReplaced(),
					original:    opt.Some(query),
					replacement: opt.Some(fbModel),
				})
			} else {
				modelSrc = SourceLauncherDefault()
				notices = append(notices, ResolutionNotice{
					kind:     NoticeKindDefaultModelReplaced(),
					original: opt.Some(query),
				})
			}
		} else {
			finalCanonical = matched.canonical
			finalWireModel = matched.wireModel
			finalTier = matched.tier
			modelEfforts = matched.efforts
			if matched.effortWire != (EffortWire{}) {
				finalEffortWire = matched.effortWire
			}
			if !matched.matchedEffort.IsNone() && resolvedEffort.IsNone() {
				resolvedEffort = matched.matchedEffort
				effortSrc = modelSrc
			}
			if matched.verification == VerificationUnverified() {
				notices = append(notices, ResolutionNotice{
					kind:     NoticeKindModelUnverified(),
					original: opt.Some(query),
				})
			}
		}
	} else {
		// No model specified in draft/preset/defaults: use channel default model if declared.
		fbModel, fbWire, fbTier, fbEfforts, fbEffWire, hasFB := fallbackPairModel(candidates, chDecl)
		if hasFB {
			finalCanonical = opt.Some(fbModel)
			finalWireModel = opt.Some(fbWire)
			finalTier = fbTier
			modelEfforts = fbEfforts
			if fbEffWire != (EffortWire{}) {
				finalEffortWire = fbEffWire
			}
		}
		modelSrc = SourceLauncherDefault()
	}

	if finalTier == EdgeTierBridgedExperimental() {
		notices = append(notices, ResolutionNotice{kind: NoticeKindBridgedExperimental()})
	}

	// Step 5: Effort validation and wire folding.
	if resolvedEffort.IsNone() && !chDecl.defaultEffort.IsNone() {
		resolvedEffort = chDecl.defaultEffort
		effortSrc = SourceLauncherDefault()
	}
	if effortSrc == (Source{}) {
		effortSrc = SourceLauncherDefault()
	}
	finalEffort := resolvedEffort
	wireEffort := resolvedEffort
	folded := FoldedNo()

	if !resolvedEffort.IsNone() {
		eff := unwrapEffort(resolvedEffort)
		if eff != EffortAuto() {
			supported := effectiveSupportedEfforts(modelEfforts, rtDecl.efforts)
			noEffortSupport := rtDecl.effortVia == EffortWireNone() && finalEffortWire != EffortWireModelSuffix()
			unsupportedLevel := len(supported.effortList) > 0 && !containsEffort(supported.effortList, eff)
			if noEffortSupport || unsupportedLevel {
				if effortSrc.IsExplicit() {
					return out.Err(effortUnsupportedFailure{
						Refusal:   fail.NewRefusal(fail.NewCode("launch.effort.unsupported")),
						runtime:   rtDecl.name,
						effort:    eff,
						supported: supported,
					})
				}
				finalEffort = opt.None[Effort]()
				wireEffort = opt.None[Effort]()
				notices = append(notices, ResolutionNotice{
					kind:          NoticeKindDefaultEffortDropped(),
					droppedEffort: opt.Some(eff),
				})
			} else if finalEffortWire == EffortWireModelSuffix() && !finalWireModel.IsNone() && eff != EffortNone() {
				baseWire := unwrapModelID(finalWireModel)
				finalWireModel = opt.Some(ModelID{modelID: baseWire.modelID + "-" + eff.word()})
				wireEffort = opt.None[Effort]()
				folded = FoldedYes()
			}
		}
	}

	// Step 6: Speed validation.
	finalSpeed := SpeedStandard()
	speedSrc := SourceLauncherDefault()
	if !merged.speed.val.IsNone() {
		reqSpeed := unwrapSpeed(merged.speed.val)
		speedSrc = merged.speed.src
		if reqSpeed == SpeedFast() && rtDecl.fastSpeed != FastSpeedSupported() {
			if speedSrc.IsExplicit() {
				return out.Err(speedUnsupportedFailure{
					Refusal: fail.NewRefusal(fail.NewCode("launch.speed.unsupported")),
					runtime: rtDecl.name,
					speed:   reqSpeed,
				})
			}
			finalSpeed = SpeedStandard()
			notices = append(notices, ResolutionNotice{kind: NoticeKindDefaultSpeedDowngraded()})
		} else {
			finalSpeed = reqSpeed
		}
	}

	// Step 7: Capability ceiling, outbound policy, planThen clamp, and readonly enforcement.
	finalCap := facts.caller.ceiling
	capSrc := SourceLauncherDefault()
	if draft.work.readonly == WorkReadonlyYes() && (merged.capability.val.IsNone() || !merged.capability.src.IsExplicit()) {
		finalCap = CapabilityReadonly()
		capSrc = SourceExplicit()
	} else if !merged.capability.val.IsNone() {
		reqCap := unwrapCapability(merged.capability.val)
		capSrc = merged.capability.src
		if reqCap.Exceeds(facts.caller.ceiling) {
			if capSrc.IsExplicit() {
				return out.Err(capabilityExceededFailure{
					Refusal:   fail.NewRefusal(fail.NewCode("launch.capability.exceeds_ceiling")),
					requested: reqCap,
					ceiling:   facts.caller.ceiling,
				})
			}
			finalCap = facts.caller.ceiling
			notices = append(notices, ResolutionNotice{kind: NoticeKindCapabilityClamped()})
		} else {
			finalCap = reqCap
		}
	}

	if finalCap == CapabilityReadonly() {
		blockedReadonly := rtDecl.enforcesReadonly == ReadonlyUnsupported() ||
			(rtDecl.enforcesReadonly == ReadonlyPromptOnly() && facts.caller.promptReadonly != PromptReadonlyAllowed())
		if blockedReadonly {
			alts := readonlyAlternatives(machine, rtDecl.name, chDecl.name, merged.model.val, facts)
			return out.Err(runtimeUnavailableFailure{
				Refusal:      fail.NewRefusal(fail.NewCode("launch.runtime.readonly_unsupported")),
				machine:      machine.id,
				runtime:      rtDecl.name,
				reason:       RuntimeBlockReadonlyUnsupported(),
				alternatives: alts,
			})
		}
	}

	finalOutbound := resolveOutbound(finalCap, draft.capability.outbound, facts.caller.outbound)
	finalPlanThen := clampPlanThen(draft.capability.planThen, facts.caller.ceiling)

	// Step 8: Emit ResolvedLaunch.
	spec := ExecSpec{
		runtime: opt.Some(rtDecl.name),
		channel: opt.Some(chDecl.name),
		model:   finalCanonical,
		effort:  finalEffort,
	}
	sources := DimensionSources{
		runtime:    rtSrc,
		channel:    chSrc,
		model:      modelSrc,
		effort:     effortSrc,
		speed:      speedSrc,
		capability: capSrc,
	}
	return out.Ok(ResolvedLaunch{
		machine:        machine.id,
		spec:           spec,
		sources:        sources,
		wireModel:      finalWireModel,
		wireEffort:     wireEffort,
		folded:         folded,
		tier:           finalTier,
		speed:          finalSpeed,
		host:           merged.host,
		workdir:        merged.workdir,
		branch:         merged.branch,
		capability:     finalCap,
		outbound:       finalOutbound,
		planThen:       finalPlanThen,
		legacyLauncher: facts.launcherAliasFor(rtDecl.name, chDecl.name),
		legacyMode:     legacyModeOf(finalCap),
		parent:         facts.caller.parent,
		todo:           draft.work.todo,
		preset:         merged.preset,
		notices:        NoticeList{noticeList: notices},
	})
}

func mergeLayers(draft LaunchDraft, facts LaunchFacts) (mergedDraft, Fail) {
	var m mergedDraft
	m.preset = draft.preset
	m.branch = draft.workdir.branch

	var preset PresetDecl
	hasPreset := false
	if !draft.preset.IsNone() {
		pName := unwrapPresetName(draft.preset)
		found, ok := facts.findPreset(pName)
		if !ok {
			return mergedDraft{}, presetUnknownFailure{
				Absence: fail.NewAbsence(fail.NewCode("launch.preset.unknown")),
				preset:  pName,
			}
		}
		preset = found
		hasPreset = true
	}

	// Placement precedence: Explicit > SpaceDefault > ModelConfig > Flexible.
	switch {
	case draft.placement.kind != (PlacementKind{}):
		m.placement = draft.placement
	case facts.spaceDefaults.placement.kind != (PlacementKind{}):
		m.placement = facts.spaceDefaults.placement
	case facts.modelDefaults.placement.kind != (PlacementKind{}):
		m.placement = facts.modelDefaults.placement
	default:
		m.placement = NewPlacementFlexible()
	}

	// Workdir precedence: Explicit > SpaceDefault > ModelConfig.
	m.workdir = firstOptWorkdir(draft.workdir.dir, facts.spaceDefaults.workdir, facts.modelDefaults.workdir)

	// Host precedence: Explicit > Preset > SpaceDefault > ModelConfig.
	m.host = firstOptHost(draft.workdir.host, preset.host, facts.spaceDefaults.host, facts.modelDefaults.host)

	// Runtime precedence: Explicit > Preset > SpaceDefault > ModelConfig.
	m.runtime = pickRuntime(draft.execution.runtime, presetOptRuntime(hasPreset, preset), facts.spaceDefaults.runtime, facts.modelDefaults.runtime)

	// Channel precedence: Explicit > Preset > SpaceDefault > ModelConfig.
	m.channel = pickChannel(draft.execution.channel, presetOptChannel(hasPreset, preset), facts.spaceDefaults.channel, facts.modelDefaults.channel)

	// Legacy launcher precedence: Explicit > Preset > SpaceDefault > ModelConfig.
	m.launcher = pickLauncher(draft.execution.launcher, presetOptLauncher(hasPreset, preset), facts.spaceDefaults.launcher, facts.modelDefaults.launcher)

	// Model precedence: Explicit > Preset > SpaceDefault > ModelConfig.
	m.model = pickModel(draft.execution.model, presetOptModel(hasPreset, preset), facts.spaceDefaults.model, facts.modelDefaults.model)

	// Effort precedence: Explicit > Preset > SpaceDefault > ModelConfig.
	m.effort = pickEffort(draft.execution.effort, presetOptEffort(hasPreset, preset), facts.spaceDefaults.effort, facts.modelDefaults.effort)

	// Speed precedence: Explicit > Preset > SpaceDefault > ModelConfig.
	m.speed = pickSpeed(draft.execution.speed, presetOptSpeed(hasPreset, preset), facts.spaceDefaults.speed, facts.modelDefaults.speed)

	// Capability precedence: Explicit > Preset > SpaceDefault > ModelConfig.
	m.capability = pickCapability(draft.capability.level, presetOptCapability(hasPreset, preset), facts.spaceDefaults.capability, facts.modelDefaults.capability)

	// Legacy launcher alias translation via specOfLauncher: a launcher from a higher-precedence layer
	// outranks lower-precedence runtime/channel/model defaults while never overriding explicit dimensions.
	if !m.launcher.val.IsNone() {
		alias := unwrapLauncherAlias(m.launcher.val)
		binding, ok := facts.findLauncher(alias)
		if !ok {
			if m.launcher.src.IsExplicit() {
				return mergedDraft{}, launcherUnknownFailure{
					Absence:  fail.NewAbsence(fail.NewCode("launch.launcher.unknown")),
					launcher: alias,
				}
			}
		} else {
			if m.runtime.val.IsNone() || m.launcher.src.Outranks(m.runtime.src) {
				m.runtime = sourcedRuntime{val: opt.Some(binding.runtime), src: m.launcher.src}
			}
			if m.channel.val.IsNone() || m.launcher.src.Outranks(m.channel.src) {
				m.channel = sourcedChannel{val: opt.Some(binding.channel), src: m.launcher.src}
			}
			if !binding.defaultModel.IsNone() && (m.model.val.IsNone() || m.launcher.src.Outranks(m.model.src)) {
				m.model = sourcedModel{val: binding.defaultModel, src: SourceLauncherDefault()}
			}
			if !binding.defaultEffort.IsNone() && (m.effort.val.IsNone() || m.launcher.src.Outranks(m.effort.src)) {
				m.effort = sourcedEffort{val: binding.defaultEffort, src: SourceLauncherDefault()}
			}
		}
	}

	return m, nil
}

func resolvePlacement(merged mergedDraft, facts LaunchFacts) (MachineFact, Fail) {
	switch merged.placement.kind {
	case PlacementKindMachine():
		targetID := unwrapMachineID(merged.placement.machine)
		m, ok := facts.findMachine(targetID)
		if !ok {
			return MachineFact{}, machineUnavailableFailure{
				Refusal: fail.NewRefusal(fail.NewCode("launch.machine.unknown")),
				machine: opt.Some(targetID),
				reason:  MachineBlockUnknown(),
			}
		}
		if m.online != MachineStatusOnline() {
			return MachineFact{}, machineUnavailableFailure{
				Refusal: fail.NewRefusal(fail.NewCode("launch.machine.offline")),
				machine: opt.Some(targetID),
				reason:  MachineBlockOffline(),
			}
		}
		return m, nil

	case PlacementKindPool():
		pool := unwrapPoolName(merged.placement.pool)
		var poolOnline []MachineFact
		for _, m := range facts.machines.machineFactList {
			if m.online == MachineStatusOnline() && m.inPool(pool) {
				poolOnline = append(poolOnline, m)
			}
		}
		return pickBestMachine(poolOnline, merged, facts)

	default:
		var online []MachineFact
		for _, m := range facts.machines.machineFactList {
			if m.online == MachineStatusOnline() {
				online = append(online, m)
			}
		}
		return pickBestMachine(online, merged, facts)
	}
}

func pickBestMachine(candidates []MachineFact, merged mergedDraft, facts LaunchFacts) (MachineFact, Fail) {
	if len(candidates) == 0 {
		return MachineFact{}, machineUnavailableFailure{
			Refusal: fail.NewRefusal(fail.NewCode("launch.machine.no_candidate")),
			reason:  MachineBlockNoCandidate(),
		}
	}
	sorted := slices.Clone(candidates)
	var scored []machineCandidate
	for _, m := range sorted {
		rtDecl, chDecl, rtSrc, chSrc, pairErr := resolveRuntimeChannel(m, merged, facts)
		if pairErr != nil {
			continue
		}
		// Prefer machines where the requested model verifies cleanly with lowest edge tier rank.
		score := 10
		if !merged.model.val.IsNone() {
			q := unwrapModelQuery(merged.model.val)
			cands := buildPairCandidates(m, rtDecl, chDecl, merged.model.val, facts)
			matched, mErr := outcome.Unpack(MatchModel(q, opt.None[Effort](), cands))
			if mErr == nil {
				score = matched.tier.rank()
				if matched.verification != VerificationVerified() {
					score += 4
				}
			} else if merged.model.src.IsExplicit() {
				continue
			} else {
				score = 8
			}
		} else {
			score = pairTierRank(m, rtDecl, chDecl)
		}
		if rtSrc == (Source{}) || chSrc == (Source{}) {
			score += 2
		}
		scored = append(scored, machineCandidate{machine: m, rank: Count{count: score}})
	}
	if len(scored) == 0 {
		// Fall back to first online candidate so downstream steps report the exact runtime/channel/model block.
		return sorted[0], nil
	}
	slices.SortStableFunc(scored, func(a, b machineCandidate) int {
		return cmp.Compare(a.rank.count, b.rank.count)
	})
	return scored[0].machine, nil
}

func resolveRuntimeChannel(
	machine MachineFact,
	merged mergedDraft,
	facts LaunchFacts,
) (RuntimeDecl, ChannelDecl, Source, Source, Fail) {
	hasRT := !merged.runtime.val.IsNone()
	hasCH := !merged.channel.val.IsNone()

	// Both runtime and channel specified.
	if hasRT && hasCH {
		rtName := unwrapRuntimeName(merged.runtime.val)
		chName := unwrapChannelName(merged.channel.val)
		rtDecl, chDecl, blockFail := validatePairOnMachine(machine, rtName, chName, merged.model.val, facts)
		if blockFail == nil {
			return rtDecl, chDecl, merged.runtime.src, merged.channel.src, nil
		}
		// If neither is explicit, allow fallback to a runnable default pair on this machine.
		if !merged.runtime.src.IsExplicit() && !merged.channel.src.IsExplicit() {
			fbRT, fbCH, fbOK := selectBestPair(machine, opt.None[RuntimeName](), opt.None[ChannelName](), merged.model.val, facts)
			if fbOK {
				return fbRT, fbCH, SourceLauncherDefault(), SourceLauncherDefault(), nil
			}
		}
		// If only runtime is explicit (channel came from preset/default), try another runnable channel for that runtime.
		if merged.runtime.src.IsExplicit() && !merged.channel.src.IsExplicit() {
			fbRT, fbCH, fbOK := selectBestPair(machine, opt.Some(rtName), opt.None[ChannelName](), merged.model.val, facts)
			if fbOK {
				return fbRT, fbCH, merged.runtime.src, SourceLauncherDefault(), nil
			}
		}
		// If only channel is explicit (runtime came from preset/default), try another runnable runtime on that channel.
		if !merged.runtime.src.IsExplicit() && merged.channel.src.IsExplicit() {
			fbRT, fbCH, fbOK := selectBestPair(machine, opt.None[RuntimeName](), opt.Some(chName), merged.model.val, facts)
			if fbOK {
				return fbRT, fbCH, SourceLauncherDefault(), merged.channel.src, nil
			}
		}
		return RuntimeDecl{}, ChannelDecl{}, Source{}, Source{}, blockFail
	}

	// Only one or neither specified: select best runnable pair matching specified dimension(s).
	fbRT, fbCH, found := selectBestPair(machine, merged.runtime.val, merged.channel.val, merged.model.val, facts)
	if found {
		rtSrc := merged.runtime.src
		if rtSrc == (Source{}) {
			rtSrc = SourceLauncherDefault()
		}
		chSrc := merged.channel.src
		if chSrc == (Source{}) {
			chSrc = SourceLauncherDefault()
		}
		return fbRT, fbCH, rtSrc, chSrc, nil
	}

	// Nothing runnable matched: emit the exact structured block reason with up to 3 alternatives.
	if hasRT {
		rtName := unwrapRuntimeName(merged.runtime.val)
		rtDecl, knownRT := facts.findRuntime(rtName)
		if !knownRT {
			return RuntimeDecl{}, ChannelDecl{}, Source{}, Source{}, runtimeUnavailableFailure{
				Refusal:      fail.NewRefusal(fail.NewCode("launch.runtime.unknown")),
				machine:      machine.id,
				runtime:      rtName,
				reason:       RuntimeBlockUnknown(),
				alternatives: runnableAlternatives(machine, rtName, ChannelName{}, merged.model.val, facts),
			}
		}
		if machine.readiness == ReadinessKnown() && !machine.hasRuntime(rtDecl.name) {
			return RuntimeDecl{}, ChannelDecl{}, Source{}, Source{}, runtimeUnavailableFailure{
				Refusal:      fail.NewRefusal(fail.NewCode("launch.runtime.not_installed")),
				machine:      machine.id,
				runtime:      rtDecl.name,
				reason:       RuntimeBlockNotInstalled(),
				alternatives: runnableAlternatives(machine, rtDecl.name, ChannelName{}, merged.model.val, facts),
			}
		}
		return RuntimeDecl{}, ChannelDecl{}, Source{}, Source{}, channelUnavailableFailure{
			Refusal:      fail.NewRefusal(fail.NewCode("launch.channel.not_ready")),
			machine:      machine.id,
			channel:      ChannelName{channelName: "native:" + rtDecl.name.runtimeName},
			reason:       ChannelBlockNotReady(),
			alternatives: runnableAlternatives(machine, rtDecl.name, ChannelName{}, merged.model.val, facts),
		}
	}

	if hasCH {
		chName := unwrapChannelName(merged.channel.val)
		chDecl, knownCH := facts.findChannel(chName)
		if !knownCH {
			return RuntimeDecl{}, ChannelDecl{}, Source{}, Source{}, channelUnavailableFailure{
				Refusal:      fail.NewRefusal(fail.NewCode("launch.channel.unknown")),
				machine:      machine.id,
				channel:      chName,
				reason:       ChannelBlockUnknown(),
				alternatives: runnableAlternatives(machine, RuntimeName{}, chName, merged.model.val, facts),
			}
		}
		reason, code := channelBlockOnMachine(machine, chDecl)
		return RuntimeDecl{}, ChannelDecl{}, Source{}, Source{}, channelUnavailableFailure{
			Refusal:      fail.NewRefusal(fail.NewCode(code)),
			machine:      machine.id,
			channel:      chName,
			reason:       reason,
			alternatives: runnableAlternatives(machine, RuntimeName{}, chName, merged.model.val, facts),
		}
	}

	return RuntimeDecl{}, ChannelDecl{}, Source{}, Source{}, machineUnavailableFailure{
		Refusal: fail.NewRefusal(fail.NewCode("launch.machine.no_candidate")),
		machine: opt.Some(machine.id),
		reason:  MachineBlockNoCandidate(),
	}
}

func validatePairOnMachine(
	machine MachineFact,
	rtName RuntimeName,
	chName ChannelName,
	modelQuery opt.Option[ModelQuery],
	facts LaunchFacts,
) (RuntimeDecl, ChannelDecl, Fail) {
	rtDecl, okRT := facts.findRuntime(rtName)
	if !okRT {
		return RuntimeDecl{}, ChannelDecl{}, runtimeUnavailableFailure{
			Refusal:      fail.NewRefusal(fail.NewCode("launch.runtime.unknown")),
			machine:      machine.id,
			runtime:      rtName,
			reason:       RuntimeBlockUnknown(),
			alternatives: runnableAlternatives(machine, rtName, chName, modelQuery, facts),
		}
	}
	chDecl, okCH := facts.findChannel(chName)
	if !okCH {
		return RuntimeDecl{}, ChannelDecl{}, channelUnavailableFailure{
			Refusal:      fail.NewRefusal(fail.NewCode("launch.channel.unknown")),
			machine:      machine.id,
			channel:      chName,
			reason:       ChannelBlockUnknown(),
			alternatives: runnableAlternatives(machine, rtName, chName, modelQuery, facts),
		}
	}
	if !pairCompatible(rtDecl, chDecl) {
		return RuntimeDecl{}, ChannelDecl{}, channelUnavailableFailure{
			Refusal:      fail.NewRefusal(fail.NewCode("launch.channel.incompatible")),
			machine:      machine.id,
			channel:      chName,
			reason:       ChannelBlockIncompatible(),
			alternatives: runnableAlternatives(machine, rtName, chName, modelQuery, facts),
		}
	}
	if machine.readiness == ReadinessKnown() && !machine.hasRuntime(rtName) {
		return RuntimeDecl{}, ChannelDecl{}, runtimeUnavailableFailure{
			Refusal:      fail.NewRefusal(fail.NewCode("launch.runtime.not_installed")),
			machine:      machine.id,
			runtime:      rtName,
			reason:       RuntimeBlockNotInstalled(),
			alternatives: runnableAlternatives(machine, rtName, chName, modelQuery, facts),
		}
	}
	if !channelReadyOnMachine(machine, chDecl) {
		reason, code := channelBlockOnMachine(machine, chDecl)
		return RuntimeDecl{}, ChannelDecl{}, channelUnavailableFailure{
			Refusal:      fail.NewRefusal(fail.NewCode(code)),
			machine:      machine.id,
			channel:      chName,
			reason:       reason,
			alternatives: runnableAlternatives(machine, rtName, chName, modelQuery, facts),
		}
	}
	return rtDecl, chDecl, nil
}

func pairCompatible(rt RuntimeDecl, ch ChannelDecl) bool {
	if !ch.runtime.IsNone() {
		bound := unwrapRuntimeName(ch.runtime)
		if bound != rt.name {
			return false
		}
		return true
	}
	if ch.kind == ChannelKindManaged() {
		return rt.managed == ManagedYes() && rt.speaksAny(ch.endpoints.protocolList)
	}
	return false
}

func channelReadyOnMachine(machine MachineFact, ch ChannelDecl) bool {
	if machine.isNotLoggedIn(ch.name) {
		return false
	}
	if ch.kind == ChannelKindManaged() {
		return machine.hasChannel(ch.name)
	}
	if machine.readiness == ReadinessKnown() {
		return machine.hasChannel(ch.name)
	}
	return true
}

func channelBlockOnMachine(machine MachineFact, ch ChannelDecl) (ChannelBlock, string) {
	if machine.isNotLoggedIn(ch.name) {
		return ChannelBlockNotLoggedIn(), "launch.channel.not_logged_in"
	}
	if ch.kind == ChannelKindManaged() && !machine.hasChannel(ch.name) {
		return ChannelBlockOutOfScope(), "launch.channel.out_of_scope"
	}
	if !machine.hasChannel(ch.name) {
		return ChannelBlockNotReady(), "launch.channel.not_ready"
	}
	return ChannelBlockIncompatible(), "launch.channel.incompatible"
}

func selectBestPair(
	machine MachineFact,
	wantRT opt.Option[RuntimeName],
	wantCH opt.Option[ChannelName],
	wantModel opt.Option[ModelQuery],
	facts LaunchFacts,
) (RuntimeDecl, ChannelDecl, bool) {
	var candidates []pairCandidate
	for _, ch := range facts.channels.channelDeclList {
		if !wantCH.IsNone() && unwrapChannelName(wantCH) != ch.name {
			continue
		}
		if !channelReadyOnMachine(machine, ch) {
			continue
		}
		for _, rt := range facts.runtimes.runtimeDeclList {
			if !wantRT.IsNone() && unwrapRuntimeName(wantRT) != rt.name {
				continue
			}
			if machine.readiness == ReadinessKnown() && !machine.hasRuntime(rt.name) {
				continue
			}
			if !pairCompatible(rt, ch) {
				continue
			}
			score := pairTierRank(machine, rt, ch)
			tier := EdgeTierNative()
			if !wantModel.IsNone() {
				q := unwrapModelQuery(wantModel)
				mc := buildPairCandidatesNoAlts(machine, rt, ch)
				matched, mErr := outcome.Unpack(MatchModel(q, opt.None[Effort](), mc))
				if mErr == nil {
					tier = matched.tier
					score = matched.tier.rank()
					if matched.verification != VerificationVerified() {
						score += 5
					}
				} else {
					score += 20
				}
			}
			candidates = append(candidates, pairCandidate{
				runtime: rt.name,
				channel: ch.name,
				tier:    tier,
				rank:    Count{count: score},
			})
		}
	}
	if len(candidates) == 0 {
		return RuntimeDecl{}, ChannelDecl{}, false
	}
	slices.SortStableFunc(candidates, func(a, b pairCandidate) int {
		return cmp.Or(
			cmp.Compare(a.rank.count, b.rank.count),
			cmp.Compare(a.channel.channelName, b.channel.channelName),
			cmp.Compare(a.runtime.runtimeName, b.runtime.runtimeName),
		)
	})
	best := candidates[0]
	rtDecl, okRT := facts.findRuntime(best.runtime)
	chDecl, okCH := facts.findChannel(best.channel)
	if !okRT || !okCH {
		return RuntimeDecl{}, ChannelDecl{}, false
	}
	return rtDecl, chDecl, true
}

func runnableAlternatives(
	machine MachineFact,
	avoidRT RuntimeName,
	avoidCH ChannelName,
	wantModel opt.Option[ModelQuery],
	facts LaunchFacts,
) ExecAlternativeList {
	var list []pairCandidate
	for _, ch := range facts.channels.channelDeclList {
		if !channelReadyOnMachine(machine, ch) {
			continue
		}
		for _, rt := range facts.runtimes.runtimeDeclList {
			if rt.name == avoidRT && ch.name == avoidCH {
				continue
			}
			if machine.readiness == ReadinessKnown() && !machine.hasRuntime(rt.name) {
				continue
			}
			if !pairCompatible(rt, ch) {
				continue
			}
			tier := EdgeTierNative()
			if !wantModel.IsNone() {
				q := unwrapModelQuery(wantModel)
				mc := buildPairCandidatesNoAlts(machine, rt, ch)
				matched, mErr := outcome.Unpack(MatchModel(q, opt.None[Effort](), mc))
				if mErr != nil || matched.verification != VerificationVerified() {
					continue
				}
				tier = matched.tier
			}
			near := 1
			if (avoidRT != (RuntimeName{}) && rt.name == avoidRT) || (avoidCH != (ChannelName{}) && ch.name == avoidCH) {
				near = 0
			}
			score := near*10 + tier.rank()
			list = append(list, pairCandidate{
				runtime: rt.name,
				channel: ch.name,
				tier:    tier,
				rank:    Count{count: score},
			})
		}
	}
	slices.SortStableFunc(list, func(a, b pairCandidate) int {
		return cmp.Or(
			cmp.Compare(a.rank.count, b.rank.count),
			cmp.Compare(a.channel.channelName, b.channel.channelName),
			cmp.Compare(a.runtime.runtimeName, b.runtime.runtimeName),
		)
	})
	out := make([]ExecAlternative, 0, min(len(list), maxAlternatives))
	for _, c := range list {
		if len(out) == maxAlternatives {
			break
		}
		out = append(out, ExecAlternative{runtime: c.runtime, channel: c.channel, tier: c.tier})
	}
	return ExecAlternativeList{execAlternativeList: out}
}

func readonlyAlternatives(
	machine MachineFact,
	avoidRT RuntimeName,
	avoidCH ChannelName,
	wantModel opt.Option[ModelQuery],
	facts LaunchFacts,
) ExecAlternativeList {
	var list []pairCandidate
	for _, ch := range facts.channels.channelDeclList {
		if !channelReadyOnMachine(machine, ch) {
			continue
		}
		for _, rt := range facts.runtimes.runtimeDeclList {
			if rt.name == avoidRT && ch.name == avoidCH {
				continue
			}
			if rt.enforcesReadonly != ReadonlyEnforced() {
				continue
			}
			if machine.readiness == ReadinessKnown() && !machine.hasRuntime(rt.name) {
				continue
			}
			if !pairCompatible(rt, ch) {
				continue
			}
			tier := EdgeTierNative()
			if !wantModel.IsNone() {
				q := unwrapModelQuery(wantModel)
				mc := buildPairCandidatesNoAlts(machine, rt, ch)
				matched, mErr := outcome.Unpack(MatchModel(q, opt.None[Effort](), mc))
				if mErr == nil {
					tier = matched.tier
				}
			}
			list = append(list, pairCandidate{
				runtime: rt.name,
				channel: ch.name,
				tier:    tier,
				rank:    Count{count: tier.rank()},
			})
		}
	}
	slices.SortStableFunc(list, func(a, b pairCandidate) int {
		return cmp.Or(
			cmp.Compare(a.rank.count, b.rank.count),
			cmp.Compare(a.channel.channelName, b.channel.channelName),
			cmp.Compare(a.runtime.runtimeName, b.runtime.runtimeName),
		)
	})
	out := make([]ExecAlternative, 0, min(len(list), maxAlternatives))
	for _, c := range list {
		if len(out) == maxAlternatives {
			break
		}
		out = append(out, ExecAlternative{runtime: c.runtime, channel: c.channel, tier: c.tier})
	}
	return ExecAlternativeList{execAlternativeList: out}
}

func buildPairCandidates(
	machine MachineFact,
	rt RuntimeDecl,
	ch ChannelDecl,
	wantModel opt.Option[ModelQuery],
	facts LaunchFacts,
) ModelCandidates {
	base := buildPairCandidatesNoAlts(machine, rt, ch)
	base.alternatives = runnableAlternatives(machine, rt.name, ch.name, wantModel, facts)
	return base
}

func buildPairCandidatesNoAlts(machine MachineFact, rt RuntimeDecl, ch ChannelDecl) ModelCandidates {
	pairOffer, hasPair := machine.findPairOffer(rt.name, ch.name)
	if hasPair {
		offers := pairOffer.offers
		if len(offers.modelOfferList) == 0 && len(ch.offers.modelOfferList) > 0 && pairOffer.state == CatalogStateKnown() {
			offers = ch.offers
		}
		return ModelCandidates{
			state:        pairOffer.state,
			policy:       ch.policy,
			offers:       offers,
			nativeFamily: rt.primaryFamily(),
		}
	}
	state := CatalogStateKnown()
	if len(ch.offers.modelOfferList) == 0 && ch.policy != ModelPolicyFixed() {
		state = CatalogStateUnknown()
	}
	return ModelCandidates{
		state:        state,
		policy:       ch.policy,
		offers:       ch.offers,
		nativeFamily: rt.primaryFamily(),
	}
}

func pairTierRank(machine MachineFact, rt RuntimeDecl, ch ChannelDecl) int {
	mc := buildPairCandidatesNoAlts(machine, rt, ch)
	if len(mc.offers.modelOfferList) == 0 {
		return 1
	}
	best := 3
	for _, o := range mc.offers.modelOfferList {
		if r := o.tier.rank(); r < best {
			best = r
		}
	}
	return best
}

func fallbackPairModel(cands ModelCandidates, ch ChannelDecl) (ModelID, ModelID, EdgeTier, EffortList, EffortWire, bool) {
	// 1. Explicit default offer in candidate list.
	for _, o := range cands.offers.modelOfferList {
		if o.isDefault == ModelDefaultYes() {
			return o.canonical, o.effectiveWireModel(), o.tier, o.efforts, o.effortWire, true
		}
	}
	// 2. Channel's declared default model.
	if !ch.defaultModel.IsNone() {
		def := unwrapModelID(ch.defaultModel)
		for _, o := range cands.offers.modelOfferList {
			if o.canonical == def {
				return o.canonical, o.effectiveWireModel(), o.tier, o.efforts, o.effortWire, true
			}
		}
		return def, def, EdgeTierNative(), EffortList{}, EffortWire{}, true
	}
	// 3. First listed offer in candidate list.
	if len(cands.offers.modelOfferList) > 0 {
		o := cands.offers.modelOfferList[0]
		return o.canonical, o.effectiveWireModel(), o.tier, o.efforts, o.effortWire, true
	}
	return ModelID{}, ModelID{}, EdgeTier{}, EffortList{}, EffortWire{}, false
}

func effectiveSupportedEfforts(modelEfforts, runtimeEfforts EffortList) EffortList {
	if len(modelEfforts.effortList) > 0 {
		return modelEfforts
	}
	return runtimeEfforts
}

func resolveOutbound(level Capability, requested opt.Option[Outbound], caller Outbound) Outbound {
	if caller == OutboundDenied() {
		return OutboundDenied()
	}
	if !requested.IsNone() {
		return unwrapOutbound(requested)
	}
	if level == CapabilityReadonly() {
		return OutboundDenied()
	}
	return OutboundAllowed()
}

func clampPlanThen(requested opt.Option[Capability], ceiling Capability) opt.Option[Capability] {
	if requested.IsNone() {
		return opt.None[Capability]()
	}
	val := unwrapCapability(requested)
	if val.Exceeds(ceiling) {
		return opt.Some(ceiling)
	}
	return opt.Some(val)
}

// --- Layer pickers ---

func pickRuntime(explicit, preset, space, model opt.Option[RuntimeName]) sourcedRuntime {
	switch {
	case !explicit.IsNone():
		return sourcedRuntime{val: explicit, src: SourceExplicit()}
	case !preset.IsNone():
		return sourcedRuntime{val: preset, src: SourcePreset()}
	case !space.IsNone():
		return sourcedRuntime{val: space, src: SourceSpaceDefault()}
	case !model.IsNone():
		return sourcedRuntime{val: model, src: SourceModelConfig()}
	default:
		return sourcedRuntime{}
	}
}

func pickChannel(explicit, preset, space, model opt.Option[ChannelName]) sourcedChannel {
	switch {
	case !explicit.IsNone():
		return sourcedChannel{val: explicit, src: SourceExplicit()}
	case !preset.IsNone():
		return sourcedChannel{val: preset, src: SourcePreset()}
	case !space.IsNone():
		return sourcedChannel{val: space, src: SourceSpaceDefault()}
	case !model.IsNone():
		return sourcedChannel{val: model, src: SourceModelConfig()}
	default:
		return sourcedChannel{}
	}
}

func pickLauncher(explicit, preset, space, model opt.Option[LauncherAlias]) sourcedLauncher {
	switch {
	case !explicit.IsNone():
		return sourcedLauncher{val: explicit, src: SourceExplicit()}
	case !preset.IsNone():
		return sourcedLauncher{val: preset, src: SourcePreset()}
	case !space.IsNone():
		return sourcedLauncher{val: space, src: SourceSpaceDefault()}
	case !model.IsNone():
		return sourcedLauncher{val: model, src: SourceModelConfig()}
	default:
		return sourcedLauncher{}
	}
}

func pickModel(explicit, preset, space, model opt.Option[ModelQuery]) sourcedModel {
	switch {
	case !explicit.IsNone():
		return sourcedModel{val: explicit, src: SourceExplicit()}
	case !preset.IsNone():
		return sourcedModel{val: preset, src: SourcePreset()}
	case !space.IsNone():
		return sourcedModel{val: space, src: SourceSpaceDefault()}
	case !model.IsNone():
		return sourcedModel{val: model, src: SourceModelConfig()}
	default:
		return sourcedModel{}
	}
}

func pickEffort(explicit, preset, space, model opt.Option[Effort]) sourcedEffort {
	switch {
	case !explicit.IsNone():
		return sourcedEffort{val: explicit, src: SourceExplicit()}
	case !preset.IsNone():
		return sourcedEffort{val: preset, src: SourcePreset()}
	case !space.IsNone():
		return sourcedEffort{val: space, src: SourceSpaceDefault()}
	case !model.IsNone():
		return sourcedEffort{val: model, src: SourceModelConfig()}
	default:
		return sourcedEffort{}
	}
}

func pickSpeed(explicit, preset, space, model opt.Option[Speed]) sourcedSpeed {
	switch {
	case !explicit.IsNone():
		return sourcedSpeed{val: explicit, src: SourceExplicit()}
	case !preset.IsNone():
		return sourcedSpeed{val: preset, src: SourcePreset()}
	case !space.IsNone():
		return sourcedSpeed{val: space, src: SourceSpaceDefault()}
	case !model.IsNone():
		return sourcedSpeed{val: model, src: SourceModelConfig()}
	default:
		return sourcedSpeed{}
	}
}

func pickCapability(explicit, preset, space, model opt.Option[Capability]) sourcedCapability {
	switch {
	case !explicit.IsNone():
		return sourcedCapability{val: explicit, src: SourceExplicit()}
	case !preset.IsNone():
		return sourcedCapability{val: preset, src: SourcePreset()}
	case !space.IsNone():
		return sourcedCapability{val: space, src: SourceSpaceDefault()}
	case !model.IsNone():
		return sourcedCapability{val: model, src: SourceModelConfig()}
	default:
		return sourcedCapability{}
	}
}

func firstOptWorkdir(a, b, c opt.Option[WorkdirPath]) opt.Option[WorkdirPath] {
	if !a.IsNone() {
		return a
	}
	if !b.IsNone() {
		return b
	}
	return c
}

func firstOptHost(a, b, c, d opt.Option[Host]) opt.Option[Host] {
	if !a.IsNone() {
		return a
	}
	if !b.IsNone() {
		return b
	}
	if !c.IsNone() {
		return c
	}
	return d
}

func presetOptRuntime(has bool, p PresetDecl) opt.Option[RuntimeName] {
	if !has {
		return opt.None[RuntimeName]()
	}
	return p.runtime
}

func presetOptChannel(has bool, p PresetDecl) opt.Option[ChannelName] {
	if !has {
		return opt.None[ChannelName]()
	}
	return p.channel
}

func presetOptLauncher(has bool, p PresetDecl) opt.Option[LauncherAlias] {
	if !has {
		return opt.None[LauncherAlias]()
	}
	return p.launcher
}

func presetOptModel(has bool, p PresetDecl) opt.Option[ModelQuery] {
	if !has {
		return opt.None[ModelQuery]()
	}
	return p.model
}

func presetOptEffort(has bool, p PresetDecl) opt.Option[Effort] {
	if !has {
		return opt.None[Effort]()
	}
	return p.effort
}

func presetOptSpeed(has bool, p PresetDecl) opt.Option[Speed] {
	if !has {
		return opt.None[Speed]()
	}
	return p.speed
}

func presetOptCapability(has bool, p PresetDecl) opt.Option[Capability] {
	if !has {
		return opt.None[Capability]()
	}
	return p.capability
}

// --- Safe Option unwrappers (only called after !IsNone()) ---

func unwrapMachineID(o opt.Option[agentref.MachineID]) agentref.MachineID {
	var zero agentref.MachineID
	return opt.Fold(o, func(v agentref.MachineID) agentref.MachineID { return v }, func() agentref.MachineID { return zero })
}

func unwrapPoolName(o opt.Option[PoolName]) PoolName {
	return opt.Fold(o, func(v PoolName) PoolName { return v }, func() PoolName { return PoolName{} })
}

func unwrapPresetName(o opt.Option[PresetName]) PresetName {
	return opt.Fold(o, func(v PresetName) PresetName { return v }, func() PresetName { return PresetName{} })
}

func unwrapLauncherAlias(o opt.Option[LauncherAlias]) LauncherAlias {
	return opt.Fold(o, func(v LauncherAlias) LauncherAlias { return v }, func() LauncherAlias { return LauncherAlias{} })
}

func unwrapRuntimeName(o opt.Option[RuntimeName]) RuntimeName {
	return opt.Fold(o, func(v RuntimeName) RuntimeName { return v }, func() RuntimeName { return RuntimeName{} })
}

func unwrapChannelName(o opt.Option[ChannelName]) ChannelName {
	return opt.Fold(o, func(v ChannelName) ChannelName { return v }, func() ChannelName { return ChannelName{} })
}

func unwrapModelQuery(o opt.Option[ModelQuery]) ModelQuery {
	return opt.Fold(o, func(v ModelQuery) ModelQuery { return v }, func() ModelQuery { return ModelQuery{} })
}

func unwrapModelID(o opt.Option[ModelID]) ModelID {
	return opt.Fold(o, func(v ModelID) ModelID { return v }, func() ModelID { return ModelID{} })
}

func unwrapEffort(o opt.Option[Effort]) Effort {
	return opt.Fold(o, func(v Effort) Effort { return v }, func() Effort { return Effort{} })
}

func unwrapSpeed(o opt.Option[Speed]) Speed {
	return opt.Fold(o, func(v Speed) Speed { return v }, func() Speed { return Speed{} })
}

func unwrapCapability(o opt.Option[Capability]) Capability {
	return opt.Fold(o, func(v Capability) Capability { return v }, func() Capability { return Capability{} })
}

func unwrapOutbound(o opt.Option[Outbound]) Outbound {
	return opt.Fold(o, func(v Outbound) Outbound { return v }, func() Outbound { return Outbound{} })
}
