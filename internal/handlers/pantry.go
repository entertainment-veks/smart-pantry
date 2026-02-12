package handlers

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"inovation-pantry/internal/models"
	"inovation-pantry/internal/store"
)

type PantryHandler struct {
	Store  *store.Store
	APIKey string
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

func (h *PantryHandler) Scan(w http.ResponseWriter, r *http.Request) {
	if h.APIKey == "" {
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

	b64 := base64.StdEncoding.EncodeToString(imgBytes)

	// Build the known ingredients list for the prompt
	ingredients := h.Store.GetIngredients()
	var names []string
	for _, ing := range ingredients {
		names = append(names, ing.Name)
	}
	ingredientList := strings.Join(names, ", ")

	prompt := fmt.Sprintf(`Look at this photo and identify any grocery items or food ingredients you can see.

Only use ingredients from this exact list: [%s]

For each ingredient you recognize from the list, estimate the quantity (count of individual items or reasonable units).

If you see items that are NOT in the list above, include them in the "unrecognized" array.

Return ONLY valid JSON in this exact format, no other text:
{"recognized": [{"name": "ingredient_name", "count": 1}], "unrecognized": ["item not in list"]}

If you cannot identify any food items, return: {"recognized": [], "unrecognized": []}`, ingredientList)

	// Build Anthropic API request
	reqBody := map[string]any{
		"model":      "claude-sonnet-4-5-20250929",
		"max_tokens": 1024,
		"messages": []map[string]any{
			{
				"role": "user",
				"content": []map[string]any{
					{
						"type": "image",
						"source": map[string]any{
							"type":         "base64",
							"media_type":   mimeType,
							"data":         b64,
						},
					},
					{
						"type": "text",
						"text": prompt,
					},
				},
			},
		},
		"system": "You are a grocery recognition assistant. Given a photo, identify ingredients. Return ONLY valid JSON.",
	}

	bodyJSON, err := json.Marshal(reqBody)
	if err != nil {
		http.Error(w, `{"error":"internal error"}`, http.StatusInternalServerError)
		return
	}

	client := &http.Client{Timeout: 30 * time.Second}
	apiReq, err := http.NewRequest("POST", "https://api.anthropic.com/v1/messages", bytes.NewReader(bodyJSON))
	if err != nil {
		http.Error(w, `{"error":"internal error"}`, http.StatusInternalServerError)
		return
	}
	apiReq.Header.Set("Content-Type", "application/json")
	apiReq.Header.Set("x-api-key", h.APIKey)
	apiReq.Header.Set("anthropic-version", "2023-06-01")

	resp, err := client.Do(apiReq)
	if err != nil {
		http.Error(w, `{"error":"failed to contact AI service"}`, http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		http.Error(w, `{"error":"AI service returned an error"}`, http.StatusBadGateway)
		return
	}

	var apiResp struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
		http.Error(w, `{"error":"failed to parse AI response"}`, http.StatusInternalServerError)
		return
	}

	// Extract text content from Claude's response
	var textContent string
	for _, block := range apiResp.Content {
		if block.Type == "text" {
			textContent = block.Text
			break
		}
	}

	if textContent == "" {
		http.Error(w, `{"error":"AI returned empty response"}`, http.StatusInternalServerError)
		return
	}

	// Extract JSON from the response (handle potential markdown code blocks)
	jsonStr := textContent
	if idx := strings.Index(jsonStr, "{"); idx >= 0 {
		jsonStr = jsonStr[idx:]
	}
	if idx := strings.LastIndex(jsonStr, "}"); idx >= 0 {
		jsonStr = jsonStr[:idx+1]
	}

	var result models.ScanResult
	if err := json.Unmarshal([]byte(jsonStr), &result); err != nil {
		http.Error(w, `{"error":"failed to parse scan results"}`, http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, result)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
