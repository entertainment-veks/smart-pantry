package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"inovation-pantry/internal/discount"
	"inovation-pantry/internal/handlers"
	"inovation-pantry/internal/models"
	"inovation-pantry/internal/store"
)

func loadJSON[T any](path string, label string) []T {
	data, err := os.ReadFile(path)
	if err != nil {
		log.Printf("No %s file (%s), starting empty", label, path)
		return nil
	}
	var items []T
	if err := json.Unmarshal(data, &items); err != nil {
		log.Printf("Warning: could not parse %s: %v", path, err)
		return nil
	}
	log.Printf("Loaded %d %s from %s", len(items), label, path)
	return items
}

func main() {
	pantryItems := loadJSON[models.PantryItem]("default_pantry.json", "pantry items")
	recipes := loadJSON[models.Recipe]("recipes.json", "recipes")
	ingredients := loadJSON[models.KnownIngredient]("ingredients.json", "ingredients")
	s := store.New(pantryItems, recipes, ingredients)

	apiKey := os.Getenv("ANTHROPIC_API_KEY")
	if apiKey == "" {
		log.Println("Warning: ANTHROPIC_API_KEY not set, photo scanning disabled")
	}
	pantryH := &handlers.PantryHandler{Store: s, APIKey: apiKey}
	recipeH := &handlers.RecipeHandler{Store: s}

	// Initialize AH discount fetcher
	ingredientNames := make([]string, len(ingredients))
	for i, ing := range ingredients {
		ingredientNames[i] = ing.Name
	}
	df := discount.NewFetcher(ingredientNames, recipes, apiKey)
	go df.Start(context.Background())
	discountH := &handlers.DiscountHandler{Fetcher: df}

	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)

	// API routes
	r.Route("/api", func(r chi.Router) {
		r.Get("/pantry", pantryH.List)
		r.Post("/pantry", pantryH.Add)
		r.Post("/pantry/cook", pantryH.Cook)
		r.Delete("/pantry/{name}", pantryH.Remove)
		r.Post("/pantry/scan", pantryH.Scan)

		r.Get("/ingredients", recipeH.Ingredients)
		r.Get("/recipes", recipeH.List)
		r.Get("/recipes/suggest", recipeH.Suggest)
		r.Get("/discounts", discountH.List)
	})

	// Serve static files
	fs := http.FileServer(http.Dir("static"))
	r.Handle("/*", fs)

	fmt.Println("Smart Pantry running on http://localhost:8080")
	log.Fatal(http.ListenAndServe(":8080", r))
}
