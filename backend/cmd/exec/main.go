package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"strings"
	"time"

	adapterlighter "github.com/SpaceCadetOG/lighter-cloud-bot/backend/adapters/lighter"
	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/appenv"
)

func main() {
	symbol := flag.String("symbol", "", "market symbol")
	side := flag.String("side", "buy", "buy or sell")
	orderType := flag.String("type", "market", "market or limit")
	price := flag.Float64("price", 0, "limit price")
	sizeUSD := flag.Float64("size-usd", 0, "order notional in usd")
	sizeContracts := flag.Float64("size-contracts", 0, "order size in contracts")
	leverage := flag.Float64("leverage", 0, "optional leverage update")
	reduceOnly := flag.Bool("reduce-only", false, "submit as reduce-only")
	clientID := flag.String("client-id", "", "optional client id")
	flag.Parse()

	appenv.LoadDotEnv()

	if strings.TrimSpace(*symbol) == "" {
		log.Fatal("-symbol is required")
	}
	if *sizeUSD <= 0 && *sizeContracts <= 0 {
		log.Fatal("-size-usd or -size-contracts must be > 0")
	}

	client, err := adapterlighter.NewFromEnv()
	if err != nil {
		log.Fatalf("init lighter adapter: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	receipt, err := client.PlaceOrder(ctx, adapterlighter.OrderRequest{
		Symbol:        *symbol,
		Side:          strings.ToLower(*side),
		Type:          strings.ToLower(*orderType),
		Price:         *price,
		HasPrice:      *price > 0,
		SizeUSD:       *sizeUSD,
		HasSizeUSD:    *sizeUSD > 0,
		SizeContracts: *sizeContracts,
		HasContracts:  *sizeContracts > 0,
		Leverage:      *leverage,
		ReduceOnly:    *reduceOnly,
		ClientID:      *clientID,
	})
	if err != nil {
		log.Fatalf("place order: %v", err)
	}

	blob, _ := json.MarshalIndent(receipt, "", "  ")
	log.Print(string(blob))
}
