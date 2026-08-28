package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/sangiya/idempotency-service/internal/idempotency"
	"github.com/sangiya/idempotency-service/internal/store"
)

func main() {
	redisAddr := os.Getenv("REDIS_ADDR")
	if redisAddr == "" {
		redisAddr = "localhost:6379"
	}

	client := redis.NewClient(&redis.Options{Addr: redisAddr})
	s := store.New(client, "idem:", 24*time.Hour)
	mw := idempotency.Middleware(s)

	mux := http.NewServeMux()
	mux.Handle("/api/orders", mw(http.HandlerFunc(placeOrder)))
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, `{"status":"ok"}`)
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	log.Printf("idempotency-service listening on :%s", port)
	log.Fatal(http.ListenAndServe(":"+port, mux))
}

var orderSeq int

func placeOrder(w http.ResponseWriter, _ *http.Request) {
	orderSeq++
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	fmt.Fprintf(w, `{"orderId":"order-%d","status":"created"}`, orderSeq)
}
