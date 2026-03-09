package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"time"

	adapterlighter "github.com/SpaceCadetOG/lighter-cloud-bot/backend/adapters/lighter"
	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/appenv"
	internal "github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/lighter"
)

func main() {
	jsonOut := flag.Bool("json", false, "emit scanner snapshot as json")
	flag.Parse()

	appenv.LoadDotEnv()

	client, err := adapterlighter.NewFromEnv()
	if err != nil {
		log.Fatalf("init lighter adapter: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	markets, err := client.Markets(ctx)
	if err != nil {
		log.Fatalf("load markets: %v", err)
	}

	inputs := make([]internal.MarketScannerInput, 0, len(markets))
	for _, market := range markets {
		inputs = append(inputs, internal.MarketScannerInput{
			Symbol:          market.Symbol,
			MarketID:        market.MarketID,
			Status:          market.Status,
			IndexPrice:      market.IndexPrice,
			MarkPrice:       market.MarkPrice,
			Change24hPct:    market.Change24h,
			OpenInterestUsd: market.OIUSD,
			Volume24hUsd:    market.VolumeUSD,
			FundingRate8h:   market.FundingRate,
		})
	}

	resp := internal.BuildMarketScanner(inputs, time.Now())
	if *jsonOut {
		blob, _ := json.MarshalIndent(resp, "", "  ")
		fmt.Println(string(blob))
		return
	}

	fmt.Printf("asOf=%s markets=%d qualified=%d\n", time.Unix(resp.GeneratedAt, 0).UTC().Format(time.RFC3339), len(resp.Markets), len(resp.Qualified))
	printRows("In-Play", resp.InPlay, func(row internal.MarketScannerRow) int { return row.InPlayScore })
	printRows("Best Long", resp.Longs, func(row internal.MarketScannerRow) int { return row.LongScore })
	printRows("Best Short", resp.Shorts, func(row internal.MarketScannerRow) int { return row.ShortScore })
}

func printRows(title string, rows []internal.MarketScannerRow, scoreFn func(internal.MarketScannerRow) int) {
	fmt.Println(title + ":")
	limit := len(rows)
	if limit > 6 {
		limit = 6
	}
	for idx := 0; idx < limit; idx++ {
		row := rows[idx]
		fmt.Printf("- %s score=%d move=%.2f%% vol=$%.0f bias=%s reason=%s\n",
			row.Symbol,
			scoreFn(row),
			row.Change24hPct,
			row.Volume24hUsd,
			row.Bias,
			row.Reason,
		)
	}
}
