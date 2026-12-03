package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sync/atomic"

	"github.com/SerraHarmankaya/Chirpy/internal/database"
	"github.com/SerraHarmankaya/Chirpy/system"
	"github.com/joho/godotenv"
	_ "github.com/lib/pq"
)

type apiConfig struct {
	fileserverHits atomic.Int32
	db             *database.Queries
}

func main() {
	godotenv.Load()
	dbURL := os.Getenv("DB_URL")
	db, err := sql.Open("postgres", dbURL)
	if err != nil {
		fmt.Println("Error connecting to the database:", err)
		return
	}
	defer db.Close()

	dbQueries := database.New(db)

	mux := http.ServeMux{}

	apiCfg := apiConfig{
		db: dbQueries,
	}

	server := &http.Server{
		Addr:    ":8080",
		Handler: &mux,
	}

	fileServer := http.FileServer(http.Dir("./"))

	fileHandler := http.StripPrefix("/app", fileServer)

	mux.Handle("/app/", apiCfg.middlewareMetricsInc(fileHandler))

	mux.HandleFunc("GET /healthz", system.ReadinessHandler)
	mux.HandleFunc("GET /admin/metrics", apiCfg.fileserverHitsHandler)
	mux.HandleFunc("POST /admin/reset", apiCfg.resetFileserverHitsHandler)
	mux.HandleFunc("POST /api/validate_chirp", apiCfg.validateChirpHandler)

	err = server.ListenAndServe()
	if err != nil {
		return
	}
}

func (cfg *apiConfig) middlewareMetricsInc(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg.fileserverHits.Add(1)
		next.ServeHTTP(w, r)
	})
}

func (cfg *apiConfig) fileserverHitsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(fmt.Sprintf("<html>\n  <body>\n    <h1>Welcome, Chirpy Admin</h1>\n    <p>Chirpy has been visited %d times!</p>\n  </body>\n</html>", cfg.fileserverHits.Load())))
}

func (cfg *apiConfig) resetFileserverHitsHandler(w http.ResponseWriter, r *http.Request) {
	cfg.fileserverHits.Store(0)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
}

func (cfg *apiConfig) validateChirpHandler(w http.ResponseWriter, r *http.Request) {

	type Chirp struct {
		Body string `json:"body"`
	}

	decoder := json.NewDecoder(r.Body)

	newChirp := Chirp{}

	err := decoder.Decode(&newChirp)

	if err != nil {
		system.RespondWithError(w, http.StatusBadRequest, "Something went wrong")
		return
	}

	if len(newChirp.Body) > 400 {
		system.RespondWithError(w, http.StatusBadRequest, "Chirp is too long")
		return
	}

	response := system.CensorString(newChirp.Body)

	system.RespondWithJSON(w, http.StatusOK, map[string]string{"cleaned_body": response})
}
