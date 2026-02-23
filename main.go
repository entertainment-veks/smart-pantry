package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"inovation-pantry/internal/ai"
	"inovation-pantry/internal/config"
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
	cfg := config.Load()

	recipes := loadJSON[models.Recipe](filepath.Join(cfg.DataDir, "recipes.json"), "recipes")
	ingredients := loadJSON[models.KnownIngredient](filepath.Join(cfg.DataDir, "ingredients.json"), "ingredients")

	db, err := store.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("Failed to open database: %v", err)
	}
	defer db.Close()

	s := store.New(db, recipes, ingredients)

	// Demo pantry seed — given to every new user on first login
	demoPantry := []models.PantryItem{{Name: "demo-eggs", Count: 2, Unit: "pcs"}}

	aiClient := ai.New(cfg.OpenAIAPIKey, cfg.OpenAIModel)
	if !aiClient.IsConfigured() {
		log.Println("Warning: OPENAI_API_KEY not set — photo scanning and AI discount matching disabled")
	}

	authH := &handlers.AuthHandler{Store: s, DemoPantry: demoPantry}
	pantryH := &handlers.PantryHandler{Store: s, AI: aiClient, PromptsDir: cfg.PromptsDir}
	recipeH := &handlers.RecipeHandler{Store: s, AI: aiClient}

	df := discount.NewFetcher(ingredients, recipes, aiClient, cfg.PromptsDir, db, cfg.DiscountCache)
	go df.Start(context.Background())
	discountH := &handlers.DiscountHandler{Fetcher: df}

	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)

	r.Route("/api", func(r chi.Router) {
		// Public routes
		r.Post("/auth/login", authH.Login)
		r.Post("/auth/logout", authH.Logout)
		r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})

		// Protected routes
		r.Group(func(r chi.Router) {
			r.Use(handlers.AuthMiddleware(s))
			r.Get("/auth/me", authH.Me)

			r.Get("/pantry", pantryH.List)
			r.Post("/pantry", pantryH.Add)
			r.Post("/pantry/cook", pantryH.Cook)
			r.Delete("/pantry/{name}", pantryH.Remove)
			r.Post("/pantry/scan", pantryH.Scan)

			r.Get("/ingredients", recipeH.Ingredients)
			r.Post("/ingredients", recipeH.AddCustomIngredient)
			r.Delete("/ingredients/{name}", recipeH.RemoveCustomIngredient)
			r.Get("/recipes", recipeH.List)
			r.Post("/recipes", recipeH.AddUserRecipe)
			r.Post("/recipes/parse", recipeH.ParseRecipe)
			r.Delete("/recipes/{id}", recipeH.DeleteUserRecipe)
			r.Get("/recipes/suggest", recipeH.Suggest)

			r.Get("/discounts", discountH.List)
		})
	})

	fs := http.FileServer(http.Dir("static"))
	r.Handle("/*", fs)

	fmt.Printf("Smart Pantry running on http://localhost:%s\n", cfg.Port)
	log.Fatal(http.ListenAndServe(":"+cfg.Port, r))
}
