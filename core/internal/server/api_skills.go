package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

type skillView struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Prompt      string    `json:"prompt"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func newSkillView(s store.Skill) skillView {
	return skillView{ID: s.ID, Name: s.Name, Description: s.Description, Prompt: s.Prompt, UpdatedAt: s.UpdatedAt.UTC()}
}

func (s *Server) listSkills(w http.ResponseWriter, r *http.Request) {
	skills, err := s.DB.Skills(r.Context())
	if err != nil {
		s.internalError(w, "list skills", err)
		return
	}
	data := make([]skillView, len(skills))
	for i, sk := range skills {
		data[i] = newSkillView(sk)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

type skillRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Prompt      *string `json:"prompt"`
}

// check checks the fields that are set; create also needs name and prompt.
func (req *skillRequest) check(create bool) *llm.APIError {
	for _, f := range []struct {
		name string
		v    *string
	}{{"name", req.Name}, {"prompt", req.Prompt}} {
		if f.v != nil {
			*f.v = strings.TrimSpace(*f.v)
		}
		if (create && f.v == nil) || (f.v != nil && *f.v == "") {
			return invalidParam(f.name, "%s", f.name+" must not be empty")
		}
	}
	return nil
}

func (s *Server) addSkill(w http.ResponseWriter, r *http.Request) {
	var req skillRequest
	if apiErr := readJSON(w, r, &req); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	if apiErr := req.check(true); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	sk := store.Skill{Name: *req.Name, Prompt: *req.Prompt}
	if req.Description != nil {
		sk.Description = *req.Description
	}
	sk, err := s.DB.AddSkill(r.Context(), sk)
	if err != nil {
		s.storeError(w, "add skill", err)
		return
	}
	writeJSON(w, http.StatusCreated, newSkillView(sk))
}

func (s *Server) updateSkill(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "skill")
	if !ok {
		return
	}
	var req skillRequest
	if apiErr := readJSON(w, r, &req); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	if apiErr := req.check(false); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	sk, err := s.DB.UpdateSkill(r.Context(), id, store.SkillPatch{Name: req.Name, Description: req.Description, Prompt: req.Prompt})
	if err != nil {
		s.storeError(w, "update skill", err)
		return
	}
	writeJSON(w, http.StatusOK, newSkillView(sk))
}

func (s *Server) deleteSkill(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "skill")
	if !ok {
		return
	}
	if err := s.DB.DeleteSkill(r.Context(), id); err != nil {
		s.storeError(w, "delete skill", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
