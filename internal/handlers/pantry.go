package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	"inovation-pantry/internal/models"
	"inovation-pantry/internal/store"
)

type PantryHandler struct {
	Store *store.Store
}

func (h *PantryHandler) List(w http.ResponseWriter, r *http.Request) {
	items := h.Store.GetPantryItems()
	writeJSON(w, http.StatusOK, items)
}

func (h *PantryHandler) Add(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid JSON"}`, http.StatusBadRequest)
		return
	}
	if req.Name == "" || req.Count <= 0 {
		http.Error(w, `{"error":"name and count > 0 required"}`, http.StatusBadRequest)
		return
	}
	h.Store.AddPantryItem(req.Name, req.Count)
	items := h.Store.GetPantryItems()
	writeJSON(w, http.StatusOK, items)
}

func (h *PantryHandler) Remove(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if name == "" {
		http.Error(w, `{"error":"name required"}`, http.StatusBadRequest)
		return
	}
	h.Store.RemovePantryItem(name)
	items := h.Store.GetPantryItems()
	writeJSON(w, http.StatusOK, items)
}

func (h *PantryHandler) Cook(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Ingredients []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		} `json:"ingredients"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid JSON"}`, http.StatusBadRequest)
		return
	}
	ings := make([]models.Ingredient, len(req.Ingredients))
	for i, v := range req.Ingredients {
		ings[i] = models.Ingredient{Name: v.Name, Count: v.Count}
	}
	h.Store.CookRecipe(ings)
	items := h.Store.GetPantryItems()
	writeJSON(w, http.StatusOK, items)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
