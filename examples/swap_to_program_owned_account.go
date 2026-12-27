package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/gagliardetto/solana-go"
	associatedtokenaccount "github.com/gagliardetto/solana-go/programs/associated-token-account"
	system "github.com/gagliardetto/solana-go/programs/system"
	token "github.com/gagliardetto/solana-go/programs/token"
	"github.com/gagliardetto/solana-go/rpc"

	"github.com/dannwee/dbc-go/common"
	"github.com/dannwee/dbc-go/helpers"
	"github.com/dannwee/dbc-go/instructions"
)

// swapToOwnerInstructions buys baseMint with SOL and pays the coins into the
// associated token account of owner. The owner does not sign and can be a
// program address, so the coins never pass through the buyer's wallet.
// The base mint must be an SPL Token mint and the pool must be quoted in SOL.
func swapToOwnerInstructions(
	config solana.PublicKey,
	baseMint solana.PublicKey,
	buyer solana.PublicKey,
	owner solana.PublicKey,
	amountIn uint64,
	minOut uint64,
) []solana.Instruction {
	quoteMint := solana.MustPublicKeyFromBase58(common.NativeMint)
	pool := helpers.DeriveDbcPoolPDA(quoteMint, baseMint, config)

	buyerWSOL, _, _ := solana.FindAssociatedTokenAddress(buyer, quoteMint)
	ownerTokenAccount, _, _ := solana.FindAssociatedTokenAddress(owner, baseMint)

	return []solana.Instruction{
		// create the buyer's WSOL account and fund it
		associatedtokenaccount.NewCreateInstruction(buyer, buyer, quoteMint).Build(),
		system.NewTransferInstruction(amountIn, buyer, buyerWSOL).Build(),
		token.NewSyncNativeInstruction(buyerWSOL).Build(),

		// create the token account that belongs to owner (skip it if it exists)
		associatedtokenaccount.NewCreateInstruction(buyer, owner, baseMint).Build(),

		// swap, with the owner's token account as the output
		instructions.Swap(
			config,
			pool,
			buyerWSOL,
			ownerTokenAccount,
			helpers.DeriveTokenVaultPDA(pool, baseMint),
			helpers.DeriveTokenVaultPDA(pool, quoteMint),
			baseMint,
			quoteMint,
			buyer,
			buyerWSOL, // using input token account as referral
			amountIn,
			minOut,
		),

		// close the WSOL account to recover its rent
		token.NewCloseAccountInstruction(buyerWSOL, buyer, buyer, []solana.PublicKey{}).Build(),
	}
}

func SwapToProgramOwnedAccount() {
	ctx := context.Background()
	client := rpc.New("https://api.mainnet-beta.solana.com")

	buyer := solana.MustPrivateKeyFromBase58("YOUR_BUYER_PRIVATE_KEY")
	config := solana.MustPublicKeyFromBase58("YOUR_CONFIG_PUBLIC_KEY")
	baseMint := solana.MustPublicKeyFromBase58("YOUR_BASE_MINT")

	// the address that will own the coins, for example a PDA of your program
	owner := solana.MustPublicKeyFromBase58("YOUR_PROGRAM_OWNED_ADDRESS")

	bh, err := client.GetLatestBlockhash(ctx, rpc.CommitmentFinalized)
	if err != nil {
		log.Fatalf("GetLatestBlockhash: %v", err)
	}
	tx, err := solana.NewTransaction(
		swapToOwnerInstructions(
			config,
			baseMint,
			buyer.PublicKey(),
			owner,
			uint64(1e7), // 0.01 SOL
			1,           // minOut, use a real quote here
		),
		bh.Value.Blockhash,
		solana.TransactionPayer(buyer.PublicKey()),
	)
	if err != nil {
		log.Fatalf("NewTransaction: %v", err)
	}
	_, err = tx.Sign(func(key solana.PublicKey) *solana.PrivateKey {
		if key.Equals(buyer.PublicKey()) {
			return &buyer
		}
		return nil
	})
	if err != nil {
		log.Fatalf("Sign: %v", err)
	}

	sig, err := client.SendTransaction(ctx, tx)
	if err != nil {
		log.Fatalf("SendTransaction: %v", err)
	}
	fmt.Printf("Transaction sent: %s\n", sig)

	// wait for confirmation by polling
	for i := 0; i < 30; i++ { // try for 30 secs
		time.Sleep(time.Second)
		resp, err := client.GetTransaction(ctx, sig, &rpc.GetTransactionOpts{
			Commitment: rpc.CommitmentFinalized,
		})
		if err != nil {
			continue
		}
		if resp != nil {
			if resp.Meta != nil && resp.Meta.Err != nil {
				log.Fatalf("Transaction failed: %v", resp.Meta.Err)
			}
			fmt.Printf("Transaction confirmed: %s\n", `https://solscan.io/tx/`+sig.String())
			return
		}
	}
	log.Fatalf("Transaction confirmation timeout")
}

// func main() {
// 	SwapToProgramOwnedAccount()
// }
