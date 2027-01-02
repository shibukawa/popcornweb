package me

import (
	"context"
	"time"

	"auction/internal/viewer"
	"auction/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// BidsInput takes nothing: the bids are the caller's own.
type BidsInput struct{}

// BidList is every bid the signed-in account placed, newest first.
type BidList struct {
	// Bids are the bids, newest first.
	Bids []Bid `json:"bids"`
	// Count is the number of bids.
	Count int `json:"count"`
}

// Bid is one bid the account placed.
type Bid struct {
	// ID identifies the bid.
	ID int `json:"id"`
	// RoomID is the room it was placed in, as rooms.get takes it.
	RoomID int `json:"roomId"`
	// RoomTitle is that room's name.
	RoomTitle string `json:"roomTitle"`
	// Subject is the item for sale.
	Subject string `json:"subject"`
	// RoomStatus is "open" while the room takes bids and "closed" after.
	RoomStatus string `json:"roomStatus"`
	// Amount is the bid, in cents.
	Amount int `json:"amount"`
	// CreatedAt is when it was placed.
	CreatedAt time.Time `json:"createdAt"`
	// IsHighest is true while this bid is the room's highest: leading in an
	// open room, winning in a closed one.
	IsHighest bool `json:"isHighest"`
}

// BidsURI is the Resource's address, not a page URL.
const BidsURI = "me/bids"

// BidsOptions: a person's bids are theirs, so only they read them, with the
// same grant as their account.
var BidsOptions = pw.ResourceOptions{Title: "Your bids", Scope: "account:read", PersonalData: true, Authorize: viewer.SignedIn}

// Bids returns every bid the signed-in account placed, newest first, with
// whether each is still its room's highest.
func Bids(ctx context.Context, in BidsInput) (BidList, error) {
	_ = in
	user, err := viewer.Account(ctx)
	if err != nil {
		return BidList{}, err
	}
	out := BidList{Bids: []Bid{}}
	for row, err := range queries.ListAccountBids(ctx, user.AccountID) {
		if err != nil {
			return BidList{}, err
		}
		out.Bids = append(out.Bids, Bid{
			ID: row.Id, RoomID: row.RoomID, RoomTitle: row.RoomTitle, Subject: row.Subject,
			RoomStatus: row.RoomStatus, Amount: row.Amount, CreatedAt: row.CreatedAt, IsHighest: row.IsHighest,
		})
	}
	out.Count = len(out.Bids)
	return out, nil
}
