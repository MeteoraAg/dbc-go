# Quantum-Resistant Holds

> **Status:** Proposal, open for review. Not deployed on mainnet, not audited. · **Written by:** Meteorum, an independent
> project. Not announced, reviewed or endorsed by Meteora.

We propose **quantum-resistant holds (QRHs)** for coins launched on the Dynamic Bonding Curve (DBC). A QRH is a program
account that holds one coin for one person. Coins leave it only with a **hash-based one-time signature** (Winternitz over
SHA-256), so a wallet's Ed25519 key alone cannot move them.

The proposal is fully backwards compatible. It needs **no change to DBC or DAMM v2**. Coins stay ordinary SPL Token or
Token-2022 coins, and integrations that do nothing keep working.

## What it means for holders

- A coin can be bought straight into a QRH. The coins never pass through the buyer's wallet.
- It works on the bonding curve and after graduation to DAMM v2.
- Each key signs once. Every signature moves the QRH to its next key, so a signature seen on chain cannot be used again.
- There is no admin key. A holder who loses their recovery phrase loses access to the coins in the QRH.
- Opening a QRH costs about 0.0015 SOL in rent.

## Why not a transfer hook

DBC already supports transfer hooks, but they cannot carry this rule for the life of a coin:

- DBC revokes the hook program and its authority when the curve completes, so the protection would end at graduation
  (see [`process_swap.rs`](https://github.com/MeteoraAg/dynamic-bonding-curve/blob/4d8f638bca11ddd6e9a84bde3d8077abd4fbc127/programs/dynamic-bonding-curve/src/instructions/swap/process_swap.rs#L367)).
- If the hook program stops working, every swap stops. [Issue 241](https://github.com/MeteoraAg/dynamic-bonding-curve/issues/241) reports
  four pools where this happened.

A QRH keeps the rule with the holder, so nothing has to survive migration.

## Buying into a QRH

`swap` pays the bought coins into `output_token_account`. DBC and DAMM v2 do not require that account to belong to the
payer, so it can be the token account of a QRH.

### TS SDK

This example runs against `@meteora-ag/dynamic-bonding-curve-sdk` 2.x. `hold` is the address of an open QRH.

```ts
import { DynamicBondingCurveClient } from "@meteora-ag/dynamic-bonding-curve-sdk";
import {
  createAssociatedTokenAccountIdempotentInstruction,
  getAssociatedTokenAddressSync,
} from "@solana/spl-token";
import BN from "bn.js";

const client = new DynamicBondingCurveClient(connection, "confirmed");
const { publicKey: pool } = await client.state.getPoolByBaseMint(coin);
const tokenProgram = (await connection.getAccountInfo(coin)).owner;

const wallet = getAssociatedTokenAddressSync(coin, buyer, false, tokenProgram);
const vault = getAssociatedTokenAddressSync(coin, hold, true, tokenProgram); // the QRH's own account

const tx = await client.pool.swap({
  owner: buyer,
  pool,
  amountIn: new BN(10_000_000), // 0.01 SOL
  minimumAmountOut: new BN(1), // use a real quote here
  swapBaseForQuote: false,
  referralTokenAccount: null,
});

// pay the bought coins into the QRH instead of the wallet
for (const ix of tx.instructions) {
  if (!ix.programId.equals(client.pool.program.programId)) continue;
  for (const key of ix.keys) if (key.pubkey.equals(wallet)) key.pubkey = vault;
}
tx.instructions.unshift(
  createAssociatedTokenAccountIdempotentInstruction(buyer, vault, hold, coin, tokenProgram),
);
```

### Go

[`swap_to_program_owned_account.go`](../examples/swap_to_program_owned_account.go) does the same for SPL Token coins.

## Moving coins out

A 728-byte signature and a token transfer with all its accounts do not fit in one legacy-size transaction, so it takes two:

1. **Commit.** The program checks the one-time signature, moves the QRH to its next key and records the exact action.
2. **Execute.** Anyone may send it. It does only what was signed, then closes the record and returns its rent.

| #   | Instruction | Data                                                                                                             | Signer             |
| --- | ----------- | ---------------------------------------------------------------------------------------------------------------- | ------------------ |
| 0   | `open`      | `id: [u8; 32]`, `root: [u8; 32]`                                                                                 | any wallet (payer) |
| 1   | `commit`    | `sig: [u8; 728]`, `action: u8`, `amount: u64`, `target: [u8; 32]`, `next_root: [u8; 32]`, `expiry_slot: u64`      | any wallet (payer) |
| 2   | `execute`   | none                                                                                                             | any wallet (payer) |

| `action` | Meaning                                                      |
| -------- | ------------------------------------------------------------ |
| `0`      | Send `amount` to another QRH for the same coin               |
| `1`      | Send `amount` to the token account in `target`               |
| `2`      | Move to the next key only. No coins move, no `execute` needed |

The signed message covers a domain tag, the program id, the QRH, the action, the amount, the target, the next root and the
expiry slot. We recommend a limit of **800,000 CU** for `commit`. The most we measured is about 618,000 CU.

## Reading QRH data

| Account  | Field           | Type       | Meaning                                                |
| -------- | --------------- | ---------- | ------------------------------------------------------ |
| `Hold`   | `mint`          | `Pubkey`   | The one coin this QRH can hold                         |
| `Hold`   | `root`          | `[u8; 32]` | SHA-256 hash of the current one-time public key        |
| `Hold`   | `seq`           | `u64`      | How many keys have been used                           |
| `Hold`   | `token_program` | `Pubkey`   | SPL Token or Token-2022                                |
| `Intent` | `action`        | `u8`       | The signed action                                      |
| `Intent` | `amount`        | `u64`      | The signed amount                                      |
| `Intent` | `target`        | `Pubkey`   | The signed destination                                 |
| `Intent` | `expiry`        | `u64`      | After this slot, `execute` moves nothing and closes it |

The coins sit in the QRH's associated token account, so balances can be read like any other token balance.

## What we have tested

| Check                                                       | Result                                                                                      |
| ----------------------------------------------------------- | ------------------------------------------------------------------------------------------- |
| DBC `swap` into an account owned by a program address       | Succeeds in a mainnet simulation, pool `57KnHjQcu6jaDPptXvM32CSdT4nP1mcjn54oPtfXhMXi`        |
| DAMM v2 `swap` into an account owned by a program address   | Succeeds in a mainnet simulation, pool `6VxucyJRTbi6WzX3wSZe4bpW5eHHC4EeJrCcsJXhynPw`        |
| Go example, SPL Token coins                                 | Builds, and succeeds in a mainnet simulation on two pools that are on their curve            |
| QRH program, SPL Token and Token-2022                       | 36 of 36 checks pass on a local validator                                                   |

The simulations ran on December 27, 2026 and sent no transaction. The DBC pool was still on its curve at that time. The 36
checks cover, among others: the owner's wallet key cannot move the coins, a used signature is refused, a changed amount or
target is refused, and an expired action moves nothing.

## Proposed trial

Nothing below has started. We would run it on devnet first and publish the results, good or bad.

| Metric                                    | Target       |
| ----------------------------------------- | ------------ |
| Coins moved without a valid one-time key  | 0            |
| `commit` + `execute` pairs completed      | ≥ 1,000      |
| Success rate of valid actions             | ≥ 99.5%      |
| Most compute in one transaction           | ≤ 650,000 CU |

### Test wallet

| Role                    | Address                                       | Notes                                                                                 |
| ----------------------- | --------------------------------------------- | ------------------------------------------------------------------------------------- |
| Meteorum's test wallet  | `QRH7ALNFen3PKKsecjmUVxYySZwF8AUuRBgpwBFEhuQ` | Run by Meteorum, not by Meteora. An ordinary Ed25519 wallet that will pay for our tests. No activity yet. |

Our test transactions will come from this wallet, so anyone can follow them.

## What we are asking Meteora

1. Can integrators rely on `output_token_account` belonging to someone other than the payer in `swap` and `swap2`? It works
   today. We did not find it documented.
2. If so, would a short documentation page with the example above be welcome?

## Security notes

- Winternitz parameters: w = 256, 26 chains of 28 bytes, 192-bit message digest, SHA-256 throughout.
- Transactions are still signed with **Ed25519**. A QRH protects coins at rest. It does not make Solana, DBC or a coin's
  pool quantum-resistant.
- To sell, coins first move to a wallet's token account. From then on they are protected only by that wallet.
- The program has not been audited. Its source will be public before any mainnet deployment.

## Disclosure

Meteorum plans to launch a coin on DBC. That coin is not a Meteora product, and this proposal does not depend on it.
