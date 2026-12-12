package server

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/robertkozinov/llm-hub/core/internal/defaults"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

type settingSpec struct {
	key      string
	def      string // "" — no default: the feature is off until set
	duration bool
	// restart: serve reads the setting only when it starts; the others apply to the
	// next request, since a change rebuilds the snapshot.
	restart bool
}

// knownSettings is every key the API may change, in the order GET lists them.
var knownSettings = func() []settingSpec {
	specs := []settingSpec{
		{key: store.SettingIntegrationsCommand, restart: true},
		{key: store.SettingShutdownTimeout, def: defaults.ShutdownTimeout.String(), duration: true, restart: true},
	}
	for _, k := range []struct {
		kind            string
		firstByte, idle string
	}{
		{provider.KindCloud, defaults.CloudFirstByteTimeout.String(), defaults.CloudIdleTimeout.String()},
		{provider.KindLocal, defaults.LocalFirstByteTimeout.String(), defaults.LocalIdleTimeout.String()},
	} {
		firstByte, idle := store.TimeoutSettings(k.kind)
		specs = append(specs,
			settingSpec{key: firstByte, def: k.firstByte, duration: true},
			settingSpec{key: idle, def: k.idle, duration: true})
	}
	return specs
}()

type settingView struct {
	Key             string  `json:"key"`
	Value           *string `json:"value"`   // null: not set, the default applies
	Default         *string `json:"default"` // null: off until set
	RestartRequired bool    `json:"restart_required"`
}

func (sp settingSpec) view(value *string) settingView {
	v := settingView{Key: sp.key, Value: value, RestartRequired: sp.restart}
	if sp.def != "" {
		v.Default = &sp.def
	}
	return v
}

// specFor answers 400 for a key the gateway does not know: a typo must not be stored
// and silently ignored.
func specFor(w http.ResponseWriter, key string) (settingSpec, bool) {
	for _, sp := range knownSettings {
		if sp.key == key {
			return sp, true
		}
	}
	keys := make([]string, len(knownSettings))
	for i, sp := range knownSettings {
		keys[i] = sp.key
	}
	writeError(w, badRequest("invalid_parameter",
		fmt.Sprintf("unknown setting %q: use one of %s", key, strings.Join(keys, ", "))))
	return settingSpec{}, false
}

func (s *Server) listSettings(w http.ResponseWriter, r *http.Request) {
	data := make([]settingView, 0, len(knownSettings))
	for _, sp := range knownSettings {
		v, ok, err := s.DB.Setting(r.Context(), sp.key)
		if err != nil {
			s.internalError(w, "list settings", err)
			return
		}
		var value *string
		if ok {
			value = &v
		}
		data = append(data, sp.view(value))
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

func (s *Server) setSetting(w http.ResponseWriter, r *http.Request) {
	sp, ok := specFor(w, r.PathValue("key"))
	if !ok {
		return
	}
	var req struct {
		Value *string `json:"value"`
	}
	if apiErr := readJSON(w, r, &req); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	if req.Value == nil || strings.TrimSpace(*req.Value) == "" {
		writeError(w, badRequest("invalid_parameter",
			fmt.Sprintf("%s: value is required; to bring back the default, unset the setting", sp.key)))
		return
	}
	value := strings.TrimSpace(*req.Value)
	if sp.duration {
		if _, err := store.ParseDuration(value); err != nil {
			writeError(w, badRequest("invalid_parameter", fmt.Sprintf("%s = %q: %v", sp.key, value, err)))
			return
		}
	}
	if err := s.change(r.Context(), func() error { return s.DB.SetSetting(r.Context(), sp.key, value) }); err != nil {
		s.internalError(w, "set setting", err)
		return
	}
	writeJSON(w, http.StatusOK, sp.view(&value))
}

func (s *Server) unsetSetting(w http.ResponseWriter, r *http.Request) {
	sp, ok := specFor(w, r.PathValue("key"))
	if !ok {
		return
	}
	if err := s.change(r.Context(), func() error { return s.DB.DeleteSetting(r.Context(), sp.key) }); err != nil {
		s.internalError(w, "unset setting", err)
		return
	}
	writeJSON(w, http.StatusOK, sp.view(nil))
}
