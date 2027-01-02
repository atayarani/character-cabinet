package api

import (
	"errors"
	"net/http"

	"github.com/atayarani/character-cabinet/internal/store"
)

// conversationReply does not expose or log store errors that can contain private archive data.
func conversationReply(w http.ResponseWriter, status int, value any, err error) {
	if err == nil {
		reply(w, status, value, nil)
		return
	}
	var size *http.MaxBytesError
	switch {
	case errors.Is(err, store.ErrInvalid):
		problem(w, http.StatusBadRequest, "Invalid conversation")
	case errors.Is(err, store.ErrNotFound):
		problem(w, http.StatusNotFound, "Conversation not found")
	case errors.Is(err, store.ErrConflict):
		problem(w, http.StatusConflict, "Conversation conflict")
	case errors.Is(err, store.ErrUnsupported):
		problem(w, http.StatusUnsupportedMediaType, "Expected application/json")
	case errors.Is(err, store.ErrTooLarge), errors.As(err, &size):
		problem(w, http.StatusRequestEntityTooLarge, "Content too large")
	default:
		problem(w, http.StatusInternalServerError, "Store operation failed")
	}
}

func (s server) saveConversation(w http.ResponseWriter, r *http.Request) {
	conversation, err := decode[store.Conversation](w, r)
	if err != nil {
		conversationReply(w, 0, nil, err)
		return
	}
	conversation, err = s.store.SaveConversation(r.Context(), conversation)
	conversationReply(w, http.StatusCreated, conversation, err)
}

func (s server) getConversation(w http.ResponseWriter, r *http.Request) {
	conversation, err := s.store.GetConversation(r.Context(), r.PathValue("id"))
	conversationReply(w, http.StatusOK, conversation, err)
}

func (s server) deleteConversation(w http.ResponseWriter, r *http.Request) {
	conversationReply(w, http.StatusNoContent, nil, s.store.DeleteConversation(r.Context(), r.PathValue("id")))
}
