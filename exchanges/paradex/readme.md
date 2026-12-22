# Paradex

Starknet perpetual DEX. `bex.New("paradex", opts)`. Linear perpetuals only, symbol `BTC/USD:USDC` (id `BTC-USD-PERP`); options and spot are not loaded.

## Features

- Markets, tickers, OHLCV (1m 3m 5m 15m 30m 1h; 4h and 1d aggregated from 1h on UTC boundaries), order book (max 100 levels), funding.
- Balance, positions, create/edit/cancel/query orders, my trades, account access.
- Websocket: order book (15 levels), trades, my trades, positions.
- Not supported: order, balance, mark price or candle streams; leverage and margin mode.

## Credentials

- `ApiSecret`: Stark private key (hex) of the account or of a registered subkey.
- `UID`: account address; optional for the main key, required for a subkey.
- `Env: "test"`: testnet.

## Order notes

- Types: `market`, `limit`.
- `clientOrderId`, `postOnly`, `reduceOnly`, `timeInForce` GTC/IOC/PO/RPI, `selfTradePrevention` (`EXPIRE_MAKER`, `EXPIRE_TAKER`, `EXPIRE_BOTH`; replaces `stp`), `recvWindow` (ms after signing the order is still accepted).
- One of `triggerPrice`, `stopLossPrice`, `takeProfitPrice` makes a conditional order. SL/TP orders are reduce-only, and amount 0 closes the position.
- Sizes and prices must be exact multiples of the 8-decimal chain scale.
- `CancelOrder` returns `canceling`.
- Closed orders are found only within the latest 1000 history rows.
- Candle `Volume` is estimated from quote volume. The venue omits buckets without trades; `FetchOHLCV` fills closed ones as flat zero-volume bars at the previous close (not before the first trade, nor when the last trade is more than 1000 resolution steps before the range).

## Funding history

Funding accrues continuously (8h premium, sampled every few seconds as a cumulative funding index). `FetchFundingRateHistory` reports it as **hourly settlements** like other venues: `Timestamp` is the hour boundary and `FundingRate` the index growth of that hour over the price, so summing a range gives what a position held over it pays; `Info.fundingIntervalHours` is 1. Each settlement costs one request. `FetchFundingRate` still returns the quoted 8h rate.

## Verification (testnet, 2026-12-08)

Verified: onboarding, authentication and token renewal, private reads, private websocket subscribe, public binary market data, some error mappings.

**Not verified**: placing, editing, cancelling, filling orders and fill/position pushes. A new account is only deployed by its first deposit (until then orders fail with `AccountRestricted`), and the test funds never arrived.

Live tests: `BANEXG_LIVE=1`, plus `PARADEX_TEST_ETH_KEY=0x<throwaway key>` for private ones (never use a key holding real funds).
