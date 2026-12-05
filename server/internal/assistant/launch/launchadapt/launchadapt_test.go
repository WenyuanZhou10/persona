package launchadapt_test

import (
	"strconv"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/launch"
	"github.com/nwverse/persona/server/internal/assistant/launch/launchadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestFactsProjectCatalogAndWireCatalog(t *testing.T) {
	var f launchadapt.Facts
	f.AddRuntime(proto.RuntimeCapability{
		Runtime:   "claude",
		Protocols: []proto.WireProtocol{proto.ProtocolAnthropicMessages},
		EffortVia: proto.EffortCLIFlag,
		Efforts:   []string{"low", "medium", "high"},
		Families:  []string{"claude"},
		Managed:   true,
	})
	f.AddRuntime(proto.RuntimeCapability{
		Runtime:   "codex",
		Protocols: []proto.WireProtocol{proto.ProtocolOpenAIResponses},
		EffortVia: proto.EffortCLIFlag,
		Efforts:   []string{"medium", "high"},
		Families:  []string{"gpt"},
		Managed:   true,
	})

	models := make([]proto.ChannelModel, 0, 18)
	for i := 1; i <= 18; i++ {
		tier := proto.EdgeNative
		if i == 2 {
			tier = proto.EdgeBridgedExperimental
		}
		models = append(models, proto.ChannelModel{
			Canonical: "synth-model-" + strconv.Itoa(i),
			Efforts:   []string{"low", "high"},
			Edges:     []proto.ChannelEdge{{Protocol: proto.ProtocolAnthropicMessages, Tier: tier}},
		})
	}
	f.AddChannel(proto.ChannelSupply{
		Name:        "gw-main",
		DisplayName: "Main Gateway",
		Kind:        proto.ChannelManaged,
		Endpoints:   []proto.WireProtocol{proto.ProtocolAnthropicMessages},
		ModelPolicy: &proto.ModelPolicy{Mode: proto.ModelPolicyFixed},
		Models:      models,
	})
	f.AddChannel(proto.ChannelSupply{
		Name:    proto.NativeChannel("codex"),
		Kind:    proto.ChannelNative,
		Runtime: "codex",
	})

	f.AddMachine(proto.MachineReadiness{
		Machine:  "node-a",
		Name:     "Node A",
		Online:   true,
		Known:    true,
		Runtimes: []string{"claude", "codex"},
		Channels: []string{"gw-main", proto.NativeChannel("codex")},
	})
	f.MarkNotLoggedIn("node-a", proto.NativeChannel("codex"))
	f.AddMachine(proto.MachineReadiness{
		Machine: "node-off",
		Name:    "Node Offline",
		Online:  false,
	})

	facts := domaintest.Ok(t, f.Build())
	all := launchadapt.WireCatalog(launchadapt.ProjectCatalog(facts, ""))
	if len(all) != 1 || all[0].Machine != "node-a" {
		t.Fatalf("all machines = %+v, want only online node-a", all)
	}
	if len(all[0].Runtimes) != 1 || all[0].Runtimes[0].Runtime != "claude" {
		t.Fatalf("node-a runtimes = %+v, want only claude (codex native not logged in)", all[0].Runtimes)
	}
	ch := all[0].Runtimes[0].Channels[0]
	if ch.Channel != "gw-main" || len(ch.Models) != 16 || ch.MoreModels != 2 {
		t.Fatalf("gw-main channel = %+v, want 16 models + 2 more", ch)
	}
	if ch.Models[0].Bridged || !ch.Models[0].Recommended {
		t.Fatalf("model 0 = %+v, want native recommended", ch.Models[0])
	}
	if !ch.Models[1].Bridged || ch.Models[1].Tier != proto.EdgeBridgedExperimental || ch.Models[1].Recommended {
		t.Fatalf("model 1 = %+v, want bridged_experimental non-recommended", ch.Models[1])
	}

	none := launchadapt.WireCatalog(launchadapt.ProjectCatalog(facts, "node-off"))
	if len(none) != 0 {
		t.Fatalf("filtered offline machine = %+v, want empty", none)
	}
}

func TestInspectFailureCapsAt8WithOverflow(t *testing.T) {
	var offers []launch.ModelOffer
	for i := 1; i <= 10; i++ {
		id := domaintest.Ok(t, launch.ParseModelID("synth-m-"+strconv.Itoa(i)))
		offers = append(offers, domaintest.Ok(t, launch.NewModelOfferBuilder(id).Build()))
	}
	cands := domaintest.Ok(t, launch.NewModelCandidatesBuilder(launch.CatalogStateKnown(), launch.ModelPolicyFixed()).
		WithOffers(launch.NewModelOfferList(offers)).
		Build())
	query := domaintest.Ok(t, launch.ParseModelQuery("unknown-model"))
	_, fail := outcome.Unpack(launch.MatchModel(query, opt.None[launch.Effort](), cands))
	if fail == nil {
		t.Fatal("expected model_not_found failure")
	}
	detail := launchadapt.InspectFailure(fail)
	if detail.Code != assistantwire.LaunchFailModelNotFound {
		t.Fatalf("code = %q, want model_not_found", detail.Code)
	}
	if len(detail.Available) != 8 || detail.MoreModels != 2 {
		t.Fatalf("available = %d, more = %d; want 8 and 2", len(detail.Available), detail.MoreModels)
	}
}
