package hub

import (
	"encoding/json/v2"
	"errors"
	"mime"
	"net/http"
	"time"
)

type pauseState struct {
	PausedUntil *string `json:"pausedUntil"`
}

func (h *Hub) pauseStateLocked() pauseState {
	if h.pausedUntil.IsZero() {
		return pauseState{}
	}
	until := h.pausedUntil.Format(time.RFC3339)
	return pauseState{PausedUntil: &until}
}

func (h *Hub) getPause(w http.ResponseWriter, r *http.Request) {
	h.pauseMu.Lock()
	h.expirePauseLocked()
	state := h.pauseStateLocked()
	h.pauseMu.Unlock()
	writeJSON(w, http.StatusOK, state)
}

func (h *Hub) putPause(w http.ResponseWriter, r *http.Request) {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/json" {
		fail(w, http.StatusUnsupportedMediaType, "Send the pause duration as JSON.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	var input struct {
		Minutes int `json:"minutes"`
	}
	var maxBytes *http.MaxBytesError
	err := json.UnmarshalRead(r.Body, &input)
	switch {
	case errors.As(err, &maxBytes):
		fail(w, http.StatusRequestEntityTooLarge, "The pause request is too large.")
	case err != nil || input.Minutes < 1 || input.Minutes > 1440:
		fail(w, http.StatusBadRequest, "Choose a whole number of minutes between 1 and 1440.")
	default:
		writeJSON(w, http.StatusOK, h.setPause(time.Duration(input.Minutes)*time.Minute))
	}
}

func (h *Hub) deletePause(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.setPause(0))
}

func (h *Hub) setPause(duration time.Duration) pauseState {
	h.pauseMu.Lock()
	defer h.pauseMu.Unlock()
	h.expirePauseLocked()
	if duration == 0 {
		h.clearPauseLocked()
		return pauseState{}
	}
	if h.pauseTimer != nil {
		h.pauseTimer.Stop()
	}
	h.pausedUntil = time.Now().UTC().Add(duration)
	var timer *time.Timer
	timer = time.AfterFunc(duration, func() {
		h.pauseMu.Lock()
		defer h.pauseMu.Unlock()
		if h.pauseTimer == timer {
			h.clearPauseLocked()
		}
	})
	h.pauseTimer = timer
	state := h.pauseStateLocked()
	h.events.publish("pause", state)
	return state
}

func (h *Hub) expirePauseLocked() {
	if !h.pausedUntil.IsZero() && !time.Now().Before(h.pausedUntil) {
		h.clearPauseLocked()
	}
}

func (h *Hub) clearPauseLocked() {
	if h.pauseTimer == nil {
		return
	}
	h.pauseTimer.Stop()
	h.pauseTimer = nil
	h.pausedUntil = time.Time{}
	h.events.publish("pause", pauseState{})
}
