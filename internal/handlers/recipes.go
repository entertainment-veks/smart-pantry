package handlers

import (
	"net/http"

	"inovation-pantry/internal/store"
)

type RecipeHandler struct {
	Store *store.Store
}

func (h *RecipeHandler) List(w http.ResponseWriter, r *http.Request) {
	recipes := h.Store.GetRecipes()
	writeJSON(w, http.StatusOK, recipes)
}

func (h *RecipeHandler) Suggest(w http.ResponseWriter, r *http.Request) {
	suggestions := h.Store.SuggestRecipes()
	writeJSON(w, http.StatusOK, suggestions)
}

func (h *RecipeHandler) Ingredients(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.Store.GetIngredients())
}
