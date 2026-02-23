package discount

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	appie "github.com/gwillem/appie-go"

	"inovation-pantry/internal/ai"
	"inovation-pantry/internal/models"
)

type Fetcher struct {
	ingredients []models.KnownIngredient
	recipes     []models.Recipe
	aiClient    *ai.Client
	promptsDir  string
	db          *sql.DB
	useCache    bool
	mu          sync.RWMutex
	discounts   []models.Discount
}

func NewFetcher(ingredients []models.KnownIngredient, recipes []models.Recipe, aiClient *ai.Client, promptsDir string, db *sql.DB, useCache bool) *Fetcher {
	return &Fetcher{
		ingredients: ingredients,
		recipes:     recipes,
		aiClient:    aiClient,
		promptsDir:  promptsDir,
		db:          db,
		useCache:    useCache,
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
	weekStart := currentWeekStart()

	// Try cache first
	if f.useCache {
		if cached, ok := f.loadCache(weekStart); ok {
			f.mu.Lock()
			f.discounts = cached
			f.mu.Unlock()
			log.Printf("AH discount: loaded %d discounts from cache (week %s)", len(cached), weekStart)
			return
		}
	} else {
		log.Println("AH discount: cache disabled, fetching fresh data")
	}

	// Fetch fresh bonus products from AH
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

	discounts, err := f.matchWithAI(ctx, products)
	if err != nil {
		log.Printf("AH discount: AI matching failed: %v", err)
		return
	}

	// Store in cache
	if f.useCache {
		f.saveCache(weekStart, discounts)
	}

	f.mu.Lock()
	f.discounts = discounts
	f.mu.Unlock()
	log.Printf("AH discount: matched %d ingredients on sale", len(discounts))
}

// currentWeekStart returns the date of the most recent Monday as "YYYY-MM-DD".
func currentWeekStart() string {
	now := time.Now()
	weekday := int(now.Weekday()) // Sunday=0 … Saturday=6
	if weekday == 0 {
		weekday = 7 // treat Sunday as day 7 so Monday is always day 1
	}
	monday := now.AddDate(0, 0, -(weekday - 1))
	return monday.Format("2006-01-02")
}

func (f *Fetcher) loadCache(weekStart string) ([]models.Discount, bool) {
	var data string
	err := f.db.QueryRow(`SELECT data FROM discount_cache WHERE week_start = ?`, weekStart).Scan(&data)
	if err != nil {
		return nil, false
	}
	var discounts []models.Discount
	if err := json.Unmarshal([]byte(data), &discounts); err != nil {
		return nil, false
	}
	return discounts, true
}

func (f *Fetcher) saveCache(weekStart string, discounts []models.Discount) {
	data, err := json.Marshal(discounts)
	if err != nil {
		return
	}
	f.db.Exec(`INSERT OR REPLACE INTO discount_cache(week_start, data) VALUES(?, ?)`, weekStart, string(data))
}

func (f *Fetcher) matchWithAI(ctx context.Context, products []appie.Product) ([]models.Discount, error) {
	if !f.aiClient.IsConfigured() {
		return nil, fmt.Errorf("AI client not configured")
	}

	type bonusItem struct {
		Title     string  `json:"title"`
		Mechanism string  `json:"mechanism"`
		PriceNow  float64 `json:"priceNow"`
		PriceWas  float64 `json:"priceWas"`
	}
	items := make([]bonusItem, 0, len(products))
	for _, p := range products {
		items = append(items, bonusItem{
			Title:     p.Title,
			Mechanism: p.BonusMechanism,
			PriceNow:  p.Price.Now,
			PriceWas:  p.Price.Was,
		})
	}
	productsJSON, _ := json.Marshal(items)

	var recipeParts []string
	for _, r := range f.recipes {
		var ings []string
		for _, i := range r.Ingredients {
			ings = append(ings, i.Name)
		}
		recipeParts = append(recipeParts, fmt.Sprintf("- %s: %s", r.Name, strings.Join(ings, ", ")))
	}

	ingredientList := make([]string, len(f.ingredients))
	for i, ing := range f.ingredients {
		ingredientList[i] = fmt.Sprintf("%s (%s)", ing.Name, ing.DefaultUnit)
	}

	prompt, err := ai.Prompt(f.promptsDir, "discounts", map[string]string{
		"IngredientList": strings.Join(ingredientList, ", "),
		"RecipeList":     strings.Join(recipeParts, "\n"),
		"Products":       string(productsJSON),
	})
	if err != nil {
		return nil, err
	}

	text, err := f.aiClient.Chat(ctx,
		"You match supermarket products to cooking ingredients. Return only JSON.",
		[]ai.Message{{Role: "user", Content: prompt}},
	)
	if err != nil {
		return nil, err
	}

	start := strings.Index(text, "[")
	end := strings.LastIndex(text, "]")
	if start < 0 || end < 0 {
		return []models.Discount{}, nil
	}

	var results []struct {
		Name      string  `json:"name"`
		Mechanism string  `json:"mechanism"`
		PriceNow  float64 `json:"priceNow"`
		PriceWas  float64 `json:"priceWas"`
	}
	if err := json.Unmarshal([]byte(text[start:end+1]), &results); err != nil {
		return nil, fmt.Errorf("failed to parse AI result: %w", err)
	}

	known := make(map[string]bool, len(f.ingredients))
	for _, ing := range f.ingredients {
		known[strings.ToLower(ing.Name)] = true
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
