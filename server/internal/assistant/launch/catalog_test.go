package launch_test

import (
	"strconv"
	"testing"

	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/assistant/launch"
	"github.com/nwverse/persona/server/internal/assistant/launch/launchtest"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
)

func TestProjectCatalogConsistencyFilteringAnd16ModelCap(t *testing.T) {
	facts := syntheticFacts(t, launch.CapabilityWorkspace(), launch.PromptReadonlyDenied())

	t.Run("projects only online machines and runnable runtime x channel pairs deterministically", func(t *testing.T) {
		view := launch.ProjectCatalog(facts, opt.None[agentref.MachineID]())
		got := launchtest.ReadCatalog(view)
		if len(got) != 2 {
			t.Fatalf("machines = %d, want 2 online machines (alpha, beta); got %+v", len(got), got)
		}
		if got[0].Machine != "alpha" || got[1].Machine != "beta" {
			t.Fatalf("machine order = [%s %s], want [alpha beta]", got[0].Machine, got[1].Machine)
		}
		// alpha has 3 runtimes sorted alphabetically: agy, claude, codex.
		if len(got[0].Runtimes) != 3 ||
			got[0].Runtimes[0].Runtime != "agy" ||
			got[0].Runtimes[1].Runtime != "claude" ||
			got[0].Runtimes[2].Runtime != "codex" {
			t.Fatalf("alpha runtimes = %+v, want [agy claude codex]", got[0].Runtimes)
		}
		// beta has only claude and codex (agy not installed), and codex excludes not_logged_in native:codex.
		if len(got[1].Runtimes) != 2 || got[1].Runtimes[0].Runtime != "claude" || got[1].Runtimes[1].Runtime != "codex" {
			t.Fatalf("beta runtimes = %+v, want [claude codex]", got[1].Runtimes)
		}
		betaCodex := got[1].Runtimes[1]
		if len(betaCodex.Channels) != 1 || betaCodex.Channels[0].Channel != "gw-alpha" {
			t.Fatalf("beta codex channels = %+v, want only [gw-alpha]", betaCodex.Channels)
		}
		// Beta's live pair offer for (codex, gw-alpha) matches what Resolve/MatchModel sees (gpt-6.1-sol only).
		if len(betaCodex.Channels[0].Models) != 1 || betaCodex.Channels[0].Models[0].Canonical != "gpt-6.1-sol" {
			t.Fatalf("beta codex gw-alpha models = %+v, want [gpt-6.1-sol]", betaCodex.Channels[0].Models)
		}
	})

	t.Run("machine filter narrows projection to one computer", func(t *testing.T) {
		view := launch.ProjectCatalog(facts, opt.Some(mustMachine(t, "beta")))
		got := launchtest.ReadCatalog(view)
		if len(got) != 1 || got[0].Machine != "beta" {
			t.Fatalf("filtered view = %+v, want only beta", got)
		}
	})

	t.Run("caps models per channel at 16 with exact overflow count and marks experimental bridges non-recommended", func(t *testing.T) {
		pAnthropic := mustProtocol(t, "anthropic_messages")
		rtClaude := domaintest.Ok(t, launch.NewRuntimeDeclBuilder(mustRuntime(t, "claude")).
			WithProtocols(launch.NewProtocolList([]launch.Protocol{pAnthropic}), launch.ManagedYes()).
			Build())

		var offers []launch.ModelOffer
		for i := 1; i <= 20; i++ {
			tier := launch.EdgeTierNative()
			if i == 2 {
				tier = launch.EdgeTierBridgedExperimental()
			}
			offers = append(offers, domaintest.Ok(t, launch.NewModelOfferBuilder(mustModelID(t, "synth-m-"+strconv.Itoa(i))).
				WithWire(tier, opt.None[launch.ModelID](), launch.EffortWireCLIFlag()).
				Build()))
		}
		ch := domaintest.Ok(t, launch.NewChannelDeclBuilder(
			mustChannel(t, "gw-large"),
			launch.ChannelKindManaged(),
			launch.ModelPolicyDiscover(),
		).
			WithEndpoints(launch.NewProtocolList([]launch.Protocol{pAnthropic})).
			WithOffers(launch.NewModelOfferList(offers), opt.None[launch.ModelID](), opt.None[launch.Effort]()).
			Build())

		m := domaintest.Ok(t, launch.NewMachineFactBuilder(
			mustMachine(t, "alpha"),
			launch.MachineStatusOnline(),
			launch.ReadinessKnown(),
		).WithInventory(
			launch.NewRuntimeNameList([]launch.RuntimeName{mustRuntime(t, "claude")}),
			launch.NewChannelNameList([]launch.ChannelName{mustChannel(t, "gw-large")}),
			launch.NewChannelNameList(nil),
		).Build())

		largeFacts := domaintest.Ok(t, launch.NewLaunchFactsBuilder().
			WithDeclarations(
				launch.NewRuntimeDeclList([]launch.RuntimeDecl{rtClaude}),
				launch.NewChannelDeclList([]launch.ChannelDecl{ch}),
				launch.NewLauncherBindingList(nil),
			).
			WithMachines(launch.NewMachineFactList([]launch.MachineFact{m})).
			Build())

		view := launch.ProjectCatalog(largeFacts, opt.None[agentref.MachineID]())
		got := launchtest.ReadCatalog(view)
		if len(got) != 1 || len(got[0].Runtimes) != 1 || len(got[0].Runtimes[0].Channels) != 1 {
			t.Fatalf("unexpected shape: %+v", got)
		}
		chView := got[0].Runtimes[0].Channels[0]
		if len(chView.Models) != 16 || chView.Overflow != 4 {
			t.Fatalf("cap = %d shown, %d overflow; want 16 shown, 4 overflow", len(chView.Models), chView.Overflow)
		}
		if chView.Models[0].Tier != "native" || !chView.Models[0].Recommended {
			t.Fatalf("model 0 = %+v, want native recommended", chView.Models[0])
		}
		if chView.Models[1].Tier != "bridged_experimental" || chView.Models[1].Recommended {
			t.Fatalf("model 1 = %+v, want bridged_experimental non-recommended", chView.Models[1])
		}
	})
}
