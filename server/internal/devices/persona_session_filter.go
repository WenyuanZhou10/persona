package devices

// The Persona-only session filter (#18347): one switch, kept in this manager's settings, that limits every one of its
// computers' Agents listings and History to the sessions Persona started. Until it is first changed, each computer's
// file default (machines[].persona_started_sessions_only) holds. GET / PUT /api/v1/machines/persona-session-filter are
// this manager's (devicewire.Routes), relayed by the hub to the manager the request names, else the
// default one (#18480).

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// personaSessionFilterKey is the settings key holding the switch (a bool); absent until it is first changed.
const personaSessionFilterKey = "agents.persona_started_sessions_only"

// personaSessionFilterMode is the stored switch, or the default (the computers' file defaults) when it was never
// changed or cannot be read now.
func (d *Devices) personaSessionFilterMode(ctx context.Context) (devicewire.PersonaSessionFilter, error) {
	if d.opts.Store == nil {
		return devicewire.PersonaSessionFilterDefault, nil
	}
	var on bool
	found, err := d.opts.Store.Setting(ctx, personaSessionFilterKey, &on)
	if !found || err != nil {
		return devicewire.PersonaSessionFilterDefault, err
	}
	return devicewire.PersonaSessionFilterOf(on), nil
}

func (m *Machine) personaSessionFilter(ctx context.Context) bool {
	mode, err := m.d.personaSessionFilterMode(ctx)
	if err != nil {
		m.d.logf("[%s] read Persona session filter: %v", m.cfg.ID, err)
	}
	switch mode {
	case devicewire.PersonaSessionFilterOn:
		return true
	case devicewire.PersonaSessionFilterOff:
		return false
	default:
		return m.cfg.PersonaStartedSessionsOnly
	}
}

func (m *Machine) olderPersonaStarts(ctx context.Context) ([]string, error) {
	if store, ok := m.d.opts.Store.(interface {
		OlderPersonaStarts(context.Context, string) ([]string, error)
	}); ok {
		return store.OlderPersonaStarts(ctx, m.cfg.ID)
	}
	return nil, nil
}

func (m *Machine) configureWithPersonaSessionFilter(ctx context.Context, peer *rpc.Peer, params map[string]any) error {
	m.personaFilterMu.Lock()
	defer m.personaFilterMu.Unlock()
	m.mu.Lock()
	supported := nodeHas(m.info, nodeproto.PersonaStartedSessionsOnly)
	m.mu.Unlock()
	on := m.personaSessionFilter(ctx)
	if supported {
		params["persona_started_sessions_only"] = on
	} else if on {
		m.d.logf("[%s] update the node to show only sessions started by Persona", m.cfg.ID)
	}
	cctx, cancel := context.WithTimeout(ctx, initialConfigureWait)
	defer cancel()
	if err := peer.Call(cctx, nodeproto.MethodConfigure, params, nil); err != nil {
		if ctx.Err() == nil {
			m.d.logf("[%s] node.configure: %v", m.cfg.ID, err)
		}
		return err
	}
	return nil
}

func (m *Machine) applyPersonaSessionFilter(ctx context.Context) {
	m.personaFilterMu.Lock()
	defer m.personaFilterMu.Unlock()
	m.mu.Lock()
	peer, online := m.peer, m.online
	supported := nodeHas(m.info, nodeproto.PersonaStartedSessionsOnly)
	m.mu.Unlock()
	if !online || peer == nil || !supported {
		return // configured on connect, once the computer supports the policy
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	on := m.personaSessionFilter(ctx)
	params := map[string]any{"persona_started_sessions_only": on}
	if on {
		ids, err := m.olderPersonaStarts(ctx)
		if err != nil {
			m.d.logf("[%s] load Persona session origins: %v", m.cfg.ID, err)
			return
		}
		params["older_persona_starts"] = ids
	}
	if err := peer.Call(ctx, nodeproto.MethodConfigure, params, nil); err != nil {
		m.d.logf("[%s] apply Persona session filter: %v", m.cfg.ID, err)
	}
}

// personaSessionFilterState is what GET / PUT /api/v1/machines/persona-session-filter answer: the switch in force,
// and whether it was ever changed (false: the computers' file defaults hold).
type personaSessionFilterState struct {
	On         bool `json:"on"`
	Configured bool `json:"configured"`
}

func (d *Devices) personaSessionFilterRoutes(mux *http.ServeMux) {
	mux.HandleFunc(devicewire.PersonaSessionFilterGetRoute, d.getPersonaSessionFilter)
	mux.HandleFunc(devicewire.PersonaSessionFilterPutRoute, d.putPersonaSessionFilter)
}

func (d *Devices) getPersonaSessionFilter(w http.ResponseWriter, r *http.Request) {
	mode, err := d.personaSessionFilterMode(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, i18n.Err("http-status.internal"))
		return
	}
	writeJSON(w, personaSessionFilterState{
		On: mode == devicewire.PersonaSessionFilterOn, Configured: mode != devicewire.PersonaSessionFilterDefault,
	})
}

// putPersonaSessionFilter: PUT {"on": bool} from a device with full credentials (the hub relays its role): stored,
// applied at once to the connected computers that support it (the others get it when they connect), and told to the
// apps (persona_session_filter) so open views reload.
func (d *Devices) putPersonaSessionFilter(w http.ResponseWriter, r *http.Request) {
	switch r.Header.Get(assistantwire.RoleHeader) {
	case "", "full":
	default:
		writeErr(w, http.StatusForbidden, i18n.Err("devices-api.persona_session_filter_read_only"))
		return
	}
	var in struct {
		On *bool `json:"on"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil || in.On == nil {
		writeErr(w, http.StatusBadRequest, i18n.Err("devices-api.need_on"))
		return
	}
	if d.opts.Store == nil {
		writeErr(w, http.StatusServiceUnavailable, i18n.Err("devices-api.no_store"))
		return
	}
	if err := d.opts.Store.PutSetting(r.Context(), personaSessionFilterKey, *in.On); err != nil {
		writeErr(w, http.StatusInternalServerError, i18n.Err("http-status.internal"))
		return
	}
	d.mu.Lock()
	ctx := d.ctx
	d.mu.Unlock()
	if ctx != nil {
		for _, m := range d.machinesNow() {
			go m.applyPersonaSessionFilter(ctx)
		}
	}
	d.broadcast(proto.AgentPreferenceEvent{Type: "persona_session_filter"}) // proto.PersonaSessionFilterEventType
	writeJSON(w, personaSessionFilterState{On: *in.On, Configured: true})
}
