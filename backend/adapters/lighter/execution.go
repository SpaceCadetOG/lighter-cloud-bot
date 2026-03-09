package lighter

import (
	"context"
	"fmt"

	lightercore "github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/lighter"
)

type OrderRequest struct {
	Symbol        string
	Side          string
	Type          string
	Price         float64
	HasPrice      bool
	SizeUSD       float64
	HasSizeUSD    bool
	SizeContracts float64
	HasContracts  bool
	Leverage      float64
	ReduceOnly    bool
	ClientID      string
	StopLossPrice float64
	TakeProfit1   float64
	TakeProfit2   float64
}

type OrderReceipt struct {
	OrderID                   string  `json:"order_id"`
	TxHash                    string  `json:"tx_hash"`
	Symbol                    string  `json:"symbol"`
	MarketID                  int     `json:"market_id"`
	SubmittedPrice            float64 `json:"submitted_price"`
	BaseAmount                float64 `json:"base_amount"`
	SizeUSD                   float64 `json:"size_usd"`
	Leverage                  float64 `json:"leverage"`
	Message                   string  `json:"message"`
	PredictedExecutionTimeMS  int64   `json:"predicted_execution_time_ms"`
	VolumeQuotaRemaining      int64   `json:"volume_quota_remaining"`
	LeverageUpdateTransaction string  `json:"leverage_update_transaction,omitempty"`
}

func (c *Client) PlaceOrder(ctx context.Context, req OrderRequest) (OrderReceipt, error) {
	if c.live == nil {
		return OrderReceipt{}, fmt.Errorf("live execution is not configured")
	}
	receipt, err := c.live.PlaceOrder(ctx, lightercore.LiveOrderRequest{
		Symbol:           req.Symbol,
		Side:             req.Side,
		Type:             req.Type,
		Price:            req.Price,
		HasPrice:         req.HasPrice,
		SizeUSD:          req.SizeUSD,
		HasSizeUSD:       req.HasSizeUSD,
		SizeContracts:    req.SizeContracts,
		HasSizeContracts: req.HasContracts,
		Leverage:         req.Leverage,
		ReduceOnly:       req.ReduceOnly,
		ClientID:         req.ClientID,
		Protection:       protectionRequest(req),
	})
	if err != nil {
		return OrderReceipt{}, err
	}
	return OrderReceipt{
		OrderID:                   receipt.TxHash,
		TxHash:                    receipt.TxHash,
		Symbol:                    receipt.Symbol,
		MarketID:                  receipt.MarketID,
		SubmittedPrice:            receipt.SubmittedPrice,
		BaseAmount:                receipt.BaseAmount,
		SizeUSD:                   receipt.SizeUSD,
		Leverage:                  receipt.Leverage,
		Message:                   receipt.Message,
		PredictedExecutionTimeMS:  receipt.PredictedExecutionTimeMS,
		VolumeQuotaRemaining:      receipt.VolumeQuotaRemaining,
		LeverageUpdateTransaction: receipt.LeverageTxHash,
	}, nil
}

func protectionRequest(req OrderRequest) *lightercore.ProtectionOrders {
	if req.StopLossPrice <= 0 && req.TakeProfit1 <= 0 && req.TakeProfit2 <= 0 {
		return nil
	}
	return &lightercore.ProtectionOrders{
		StopLossPrice: req.StopLossPrice,
		TakeProfit1:   req.TakeProfit1,
		TakeProfit2:   req.TakeProfit2,
	}
}
