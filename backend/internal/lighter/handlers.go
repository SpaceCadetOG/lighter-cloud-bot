package internal

import (
	"encoding/json"
	"net/http"
)

func (e *BotEngine) HandleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeBotJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeBotJSON(w, http.StatusOK, e.Status())
}

func (e *BotEngine) HandleControl(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeBotJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	var req struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeBotJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}

	switch req.Action {
	case "start":
		if err := e.Start(); err != nil {
			writeBotJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
	case "stop":
		e.Stop()
	default:
		writeBotJSON(w, http.StatusBadRequest, map[string]string{"error": "action must be start or stop"})
		return
	}

	writeBotJSON(w, http.StatusOK, e.Status())
}

func writeBotJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
