# 🥕 Smart Pantry

Track your kitchen ingredients, get recipe suggestions, and see what's on sale.

## Features

- Pantry management with units (g, ml, pcs, tsp)
- AI-powered recipe suggestions based on what you have
- Albert Heijn weekly bonus badge on missing ingredients
- Photo scan to recognize ingredients (OpenAI Vision)
- Per-user accounts with 30-day sessions

## Quick Start (Docker)

```bash
docker run -p 8080:8080 -v pantry-data:/app/data \
  -e OPENAI_API_KEY=sk-... ghcr.io/entertainment-veks/smart-pantry
```

## Manual

```bash
cp .env.example .env   # add OPENAI_API_KEY
go run -mod=vendor main.go
```

## Configuration

| Variable | Default | Description |
|---|---|---|
| `OPENAI_API_KEY` | — | Required for photo scan and discount matching |
| `OPENAI_MODEL` | `gpt-4o` | Model to use |
| `PORT` | `8080` | HTTP port |
| `DB_PATH` | `data/pantry.db` | SQLite file path |
| `DISCOUNT_CACHE` | `true` | Cache AH discounts for the week |
