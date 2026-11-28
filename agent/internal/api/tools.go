package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/installer"
	"deployhelper/agent/internal/runner"
)

// allTools is the built-in catalog followed by the user's custom tools,
// each with its current installed state.
func (s *Server) allTools(ctx context.Context) ([]installer.Tool, error) {
	d, _ := s.selectedDistro()
	tools := installer.CheckAll(ctx, d)

	custom, err := s.DB.ListCustomTools()
	if err != nil {
		return nil, err
	}
	for _, c := range custom {
		installed, version := installer.CheckCustom(ctx, c.CheckCmd)
		tools = append(tools, installer.Tool{
			ID:        c.ID,
			Name:      c.Name,
			Installed: installed,
			Version:   version,
			Custom:    true,
			Checkable: strings.TrimSpace(c.CheckCmd) != "",
		})
	}
	return tools, nil
}

func (s *Server) handleCreateCustomTool(w http.ResponseWriter, r *http.Request) {
	var req db.CustomTool
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<17)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("invalid request body"))
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.CheckCmd = strings.TrimSpace(req.CheckCmd)
	req.InstallCmd = strings.TrimSpace(req.InstallCmd)

	switch {
	case req.Name == "" || len(req.Name) > 40:
		writeErr(w, http.StatusBadRequest, errors.New("name is required (40 characters max)"))
		return
	case req.InstallCmd == "" || len(req.InstallCmd) > 8000:
		writeErr(w, http.StatusBadRequest, errors.New("an install command is required"))
		return
	case len(req.CheckCmd) > 2000:
		writeErr(w, http.StatusBadRequest, errors.New("check command is too long"))
		return
	}
	if _, builtin := installer.ScriptFor(strings.ToLower(req.Name), installer.Distros[0]); builtin {
		writeErr(w, http.StatusConflict, errors.New("that name is already a built-in tool"))
		return
	}

	req.ID = uuid.NewString()
	if err := s.DB.CreateCustomTool(&req); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			writeErr(w, http.StatusConflict, errors.New("a custom tool with that name already exists"))
			return
		}
		log.Printf("create custom tool: %v", err)
		writeErr(w, http.StatusInternalServerError, errors.New("could not save tool"))
		return
	}
	writeJSON(w, http.StatusCreated, req)
}

func (s *Server) handleDeleteCustomTool(w http.ResponseWriter, r *http.Request) {
	if err := s.DB.DeleteCustomTool(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleInstallCustomTool(w http.ResponseWriter, r *http.Request) {
	t, err := s.DB.GetCustomTool(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("not found"))
		return
	}
	jobID := runner.NewJobID()
	go func() {
		res := s.Runner.RunScript(context.Background(), jobID, "set -e\n"+t.InstallCmd, "/", nil)
		log.Printf("custom install %q finished: code=%d err=%v", t.Name, res.Code, res.Err)
	}()
	writeJSON(w, http.StatusAccepted, map[string]string{"jobId": jobID})
}
