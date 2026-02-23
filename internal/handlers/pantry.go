package handlers

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"inovation-pantry/internal/ai"
	"inovation-pantry/internal/models"
	"inovation-pantry/internal/store"
)

type PantryHandler struct {
	Store      *store.Store
	AI         *ai.Client
	PromptsDir string
}

func (h *PantryHandler) List(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserIDFromContext(r.Context())
	writeJSON(w, http.StatusOK, h.Store.GetPantryItems(userID))
}

func (h *PantryHandler) Add(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserIDFromContext(r.Context())
	var req struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
		Unit  string `json:"unit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid JSON"}`, http.StatusBadRequest)
		return
	}
	if req.Name == "" || req.Count <= 0 {
		http.Error(w, `{"error":"name and count > 0 required"}`, http.StatusBadRequest)
		return
	}
	h.Store.AddPantryItem(userID, req.Name, req.Count, req.Unit)
	h.Store.LogEvent(userID, "add_item",
		fmt.Sprintf(`{"name":%q,"count":%d,"unit":%q}`, req.Name, req.Count, req.Unit),
		r.RemoteAddr, r.Header.Get("User-Agent"))
	writeJSON(w, http.StatusOK, h.Store.GetPantryItems(userID))
}

func (h *PantryHandler) Remove(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserIDFromContext(r.Context())
	name := chi.URLParam(r, "name")
	if name == "" {
		http.Error(w, `{"error":"name required"}`, http.StatusBadRequest)
		return
	}
	h.Store.RemovePantryItem(userID, name)
	h.Store.LogEvent(userID, "remove_item", fmt.Sprintf(`{"name":%q}`, name),
		r.RemoteAddr, r.Header.Get("User-Agent"))
	writeJSON(w, http.StatusOK, h.Store.GetPantryItems(userID))
}

func (h *PantryHandler) Cook(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserIDFromContext(r.Context())
	var req struct {
		Recipe      string `json:"recipe"`
		Ingredients []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
			Unit  string `json:"unit"`
		} `json:"ingredients"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid JSON"}`, http.StatusBadRequest)
		return
	}
	ings := make([]models.Ingredient, len(req.Ingredients))
	for i, v := range req.Ingredients {
		ings[i] = models.Ingredient{Name: v.Name, Count: v.Count, Unit: v.Unit}
	}
	h.Store.CookRecipe(userID, ings)
	h.Store.LogEvent(userID, "cook_recipe",
		fmt.Sprintf(`{"recipe":%q,"count":%d}`, req.Recipe, len(ings)),
		r.RemoteAddr, r.Header.Get("User-Agent"))
	writeJSON(w, http.StatusOK, h.Store.GetPantryItems(userID))
}

func (h *PantryHandler) Scan(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserIDFromContext(r.Context())
	if !h.AI.IsConfigured() {
		http.Error(w, `{"error":"photo scanning is not configured"}`, http.StatusServiceUnavailable)
		return
	}

	if err := r.ParseMultipartForm(10 << 20); err != nil {
		http.Error(w, `{"error":"file too large or invalid form"}`, http.StatusBadRequest)
		return
	}
	file, _, err := r.FormFile("photo")
	if err != nil {
		http.Error(w, `{"error":"no photo uploaded"}`, http.StatusBadRequest)
		return
	}
	defer file.Close()

	imgBytes, err := io.ReadAll(file)
	if err != nil {
		http.Error(w, `{"error":"failed to read image"}`, http.StatusInternalServerError)
		return
	}

	mimeType := http.DetectContentType(imgBytes)
	if !strings.HasPrefix(mimeType, "image/") {
		http.Error(w, `{"error":"uploaded file is not an image"}`, http.StatusBadRequest)
		return
	}

	ingredients := h.Store.GetIngredients()
	var names []string
	for _, ing := range ingredients {
		names = append(names, ing.Name)
	}

	prompt, err := ai.Prompt(h.PromptsDir, "scan", map[string]string{
		"IngredientList": strings.Join(names, ", "),
	})
	if err != nil {
		http.Error(w, `{"error":"prompt configuration error"}`, http.StatusInternalServerError)
		return
	}

	b64 := base64.StdEncoding.EncodeToString(imgBytes)
	dataURL := "data:" + mimeType + ";base64," + b64

	text, err := h.AI.Chat(r.Context(),
		"You are a grocery recognition assistant. Return ONLY valid JSON.",
		[]ai.Message{
			{
				Role: "user",
				Content: []ai.ContentPart{
					{Type: "image_url", ImageURL: &ai.ImageURL{URL: dataURL}},
					{Type: "text", Text: prompt},
				},
			},
		},
	)
	if err != nil {
		http.Error(w, `{"error":"AI service error"}`, http.StatusBadGateway)
		return
	}

	jsonStr := extractJSON(text, "{", "}")
	var result models.ScanResult
	if err := json.Unmarshal([]byte(jsonStr), &result); err != nil {
		http.Error(w, `{"error":"failed to parse scan results"}`, http.StatusInternalServerError)
		return
	}

	// Attach canonical units to recognised ingredients
	for i, ing := range result.Recognized {
		if ing.Unit == "" {
			result.Recognized[i].Unit = h.Store.DefaultUnit(ing.Name)
		}
	}

	h.Store.LogEvent(userID, "scan_photo",
		fmt.Sprintf(`{"recognized":%d,"unrecognized":%d}`, len(result.Recognized), len(result.Unrecognized)),
		r.RemoteAddr, r.Header.Get("User-Agent"))

	writeJSON(w, http.StatusOK, result)
}

// extractJSON extracts the first JSON object or array from a string.
func extractJSON(s, open, close string) string {
	start := strings.Index(s, open)
	end := strings.LastIndex(s, close)
	if start < 0 || end < 0 {
		return "{}"
	}
	return s[start : end+1]
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
