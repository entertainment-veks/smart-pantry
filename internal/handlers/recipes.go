package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"inovation-pantry/internal/ai"
	"inovation-pantry/internal/models"
	"inovation-pantry/internal/store"
)

type RecipeHandler struct {
	Store *store.Store
	AI    *ai.Client
}

const maxRecipeParseChars = 3000

func (h *RecipeHandler) List(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserIDFromContext(r.Context())
	writeJSON(w, http.StatusOK, h.Store.GetAllRecipes(userID))
}

func (h *RecipeHandler) Suggest(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserIDFromContext(r.Context())
	suggestions := h.Store.SuggestRecipes(userID)
	h.Store.LogEvent(userID, "suggest_recipes",
		fmt.Sprintf(`{"count":%d}`, len(suggestions)),
		r.RemoteAddr, r.Header.Get("User-Agent"))
	writeJSON(w, http.StatusOK, suggestions)
}

func (h *RecipeHandler) Ingredients(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserIDFromContext(r.Context())
	writeJSON(w, http.StatusOK, h.Store.GetAllIngredients(userID))
}

func (h *RecipeHandler) AddCustomIngredient(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserIDFromContext(r.Context())
	var req struct {
		Name string `json:"name"`
		Unit string `json:"unit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name required"})
		return
	}
	if err := h.Store.AddCustomIngredient(userID, req.Name, req.Unit); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, h.Store.GetAllIngredients(userID))
}

func (h *RecipeHandler) RemoveCustomIngredient(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserIDFromContext(r.Context())
	name := chi.URLParam(r, "name")
	h.Store.RemoveCustomIngredient(userID, name)
	writeJSON(w, http.StatusOK, h.Store.GetAllIngredients(userID))
}

// ParseRecipe uses AI to extract structured recipe data from plain text.
func (h *RecipeHandler) ParseRecipe(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserIDFromContext(r.Context())
	var req struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	if len(req.Text) > maxRecipeParseChars {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": fmt.Sprintf("text too long (max %d characters)", maxRecipeParseChars),
		})
		return
	}
	if strings.TrimSpace(req.Text) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "text required"})
		return
	}
	if !h.AI.IsConfigured() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "AI not configured — enter recipe manually"})
		return
	}

	prompt := `Parse this recipe and return ONLY a JSON object with these exact fields:
- "name": recipe name (string)
- "description": one-sentence description in English (string)
- "imageEmoji": one relevant food emoji (string)
- "cookTimeMin": total cook time in minutes (number)
- "ingredients": array of {"name": lowercase singular, "count": number, "unit": one of "g","ml","pcs","tsp"}
- "instructions": numbered steps as a single string, each step on its own line

Recipe text:
` + req.Text

	text, err := h.AI.Chat(r.Context(),
		"You are a recipe parser. Return ONLY valid JSON, no markdown code blocks.",
		[]ai.Message{{Role: "user", Content: []ai.ContentPart{{Type: "text", Text: prompt}}}},
	)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "AI error: " + err.Error()})
		return
	}

	jsonStr := extractJSON(text, "{", "}")
	var recipe models.Recipe
	if err := json.Unmarshal([]byte(jsonStr), &recipe); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not parse AI response"})
		return
	}

	h.Store.LogEvent(userID, "parse_recipe",
		fmt.Sprintf(`{"chars":%d,"name":%q}`, len(req.Text), recipe.Name),
		r.RemoteAddr, r.Header.Get("User-Agent"))

	writeJSON(w, http.StatusOK, recipe)
}

// AddUserRecipe saves a user-created recipe.
func (h *RecipeHandler) AddUserRecipe(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserIDFromContext(r.Context())
	username, _ := h.Store.GetUserByID(userID)

	var req models.Recipe
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name required"})
		return
	}
	req.Source = username

	id, err := h.Store.AddUserRecipe(userID, req)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save recipe"})
		return
	}
	req.ID = fmt.Sprintf("u-%d", id)

	h.Store.LogEvent(userID, "add_recipe",
		fmt.Sprintf(`{"name":%q,"ingredients":%d}`, req.Name, len(req.Ingredients)),
		r.RemoteAddr, r.Header.Get("User-Agent"))

	writeJSON(w, http.StatusOK, req)
}

// DeleteUserRecipe removes a user's own recipe.
func (h *RecipeHandler) DeleteUserRecipe(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserIDFromContext(r.Context())
	recipeID := chi.URLParam(r, "id")
	h.Store.DeleteUserRecipe(userID, recipeID)
	h.Store.LogEvent(userID, "delete_recipe",
		fmt.Sprintf(`{"id":%q}`, recipeID),
		r.RemoteAddr, r.Header.Get("User-Agent"))
	w.WriteHeader(http.StatusOK)
}
