package discount

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	appie "github.com/gwillem/appie-go"

	"inovation-pantry/internal/models"
)

type Fetcher struct {
	ingredientNames []string
	recipes         []models.Recipe
	apiKey          string
	mu              sync.RWMutex
	discounts       []models.Discount
}

func NewFetcher(ingredientNames []string, recipes []models.Recipe, apiKey string) *Fetcher {
	return &Fetcher{
		ingredientNames: ingredientNames,
		recipes:         recipes,
		apiKey:          apiKey,
	}
}

func (f *Fetcher) Start(ctx context.Context) {
	f.refresh(ctx)
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			f.refresh(ctx)
		}
	}
}

func (f *Fetcher) refresh(ctx context.Context) {
	client := appie.New()
	if err := client.GetAnonymousToken(ctx); err != nil {
		log.Printf("AH discount: failed to get token: %v", err)
		return
	}

	products, err := client.GetBonusProducts(ctx)
	if err != nil {
		log.Printf("AH discount: failed to get bonus products: %v", err)
		return
	}

	log.Printf("AH discount: fetched %d bonus products, matching with AI...", len(products))

	// Build compact product list for Claude
	type bonusItem struct {
		Title     string  `json:"title"`
		Mechanism string  `json:"mechanism"`
		PriceNow  float64 `json:"priceNow"`
		PriceWas  float64 `json:"priceWas"`
	}
	var items []bonusItem
	for _, p := range products {
		items = append(items, bonusItem{
			Title:     p.Title,
			Mechanism: p.BonusMechanism,
			PriceNow:  p.Price.Now,
			PriceWas:  p.Price.Was,
		})
	}

	discounts, err := f.matchWithAI(ctx, items)
	if err != nil {
		log.Printf("AH discount: AI matching failed: %v", err)
		return
	}

	f.mu.Lock()
	f.discounts = discounts
	f.mu.Unlock()
	log.Printf("AH discount: AI matched %d ingredients on sale", len(discounts))
}

func (f *Fetcher) matchWithAI(ctx context.Context, items any) ([]models.Discount, error) {
	if f.apiKey == "" {
		return nil, fmt.Errorf("no API key")
	}

	itemsJSON, _ := json.Marshal(items)

	// Build recipe summary for context
	var recipeParts []string
	for _, r := range f.recipes {
		var ings []string
		for _, i := range r.Ingredients {
			ings = append(ings, i.Name)
		}
		recipeParts = append(recipeParts, fmt.Sprintf("- %s: %s", r.Name, strings.Join(ings, ", ")))
	}
	recipeList := strings.Join(recipeParts, "\n")

	prompt := fmt.Sprintf(`You are a grocery matching assistant. I have a list of supermarket products currently on discount, and I need you to match them to my known ingredients list.

Known ingredients: [%s]

Recipes that use these ingredients:
%s

Discount products (JSON):
%s

For each discount product, determine if it corresponds to one of the known ingredients. Consider:
- Products are in Dutch (e.g. "AH Verse champignons" = mushroom, "AH Kipfilet" = chicken)
- Only match if the product could genuinely be used as that ingredient in the listed recipes
- A pasta sauce is NOT "tomato" - match actual raw/basic ingredients only
- One known ingredient per product maximum

Return ONLY valid JSON array:
[{"name": "known_ingredient_name", "mechanism": "discount description", "priceNow": 1.99, "priceWas": 2.49, "product": "original product title"}]

If no products match, return: []`,
		strings.Join(f.ingredientNames, ", "),
		recipeList,
		string(itemsJSON))

	reqBody := map[string]any{
		"model":      "claude-sonnet-4-5-20250929",
		"max_tokens": 2048,
		"messages": []map[string]any{
			{"role": "user", "content": prompt},
		},
		"system": "You match Dutch supermarket products to English ingredient names. Be precise - only match genuine ingredient matches suitable for cooking recipes. Return only JSON.",
	}

	bodyJSON, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	httpClient := &http.Client{Timeout: 60 * time.Second}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://api.anthropic.com/v1/messages", bytes.NewReader(bodyJSON))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", f.apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("API request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API returned status %d", resp.StatusCode)
	}

	var apiResp struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	var text string
	for _, block := range apiResp.Content {
		if block.Type == "text" {
			text = block.Text
			break
		}
	}

	// Extract JSON array from response
	start := strings.Index(text, "[")
	end := strings.LastIndex(text, "]")
	if start < 0 || end < 0 {
		return []models.Discount{}, nil
	}
	jsonStr := text[start : end+1]

	var results []struct {
		Name      string  `json:"name"`
		Mechanism string  `json:"mechanism"`
		PriceNow  float64 `json:"priceNow"`
		PriceWas  float64 `json:"priceWas"`
		Product   string  `json:"product"`
	}
	if err := json.Unmarshal([]byte(jsonStr), &results); err != nil {
		return nil, fmt.Errorf("failed to parse AI result: %w", err)
	}

	// Deduplicate by ingredient name, validate against known list
	known := make(map[string]bool, len(f.ingredientNames))
	for _, n := range f.ingredientNames {
		known[strings.ToLower(n)] = true
	}

	seen := map[string]bool{}
	var discounts []models.Discount
	for _, r := range results {
		lower := strings.ToLower(r.Name)
		if !known[lower] || seen[lower] {
			continue
		}
		seen[lower] = true
		discounts = append(discounts, models.Discount{
			Name:      lower,
			Mechanism: r.Mechanism,
			PriceNow:  r.PriceNow,
			PriceWas:  r.PriceWas,
		})
	}

	return discounts, nil
}

func (f *Fetcher) GetDiscounts() []models.Discount {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.discounts == nil {
		return []models.Discount{}
	}
	return f.discounts
}
