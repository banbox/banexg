# Supported venues

[English README](../readme.md) | [中文 README](../readme.cn.md)

Capabilities come from the code (`bex.Describe`). A capability means the adapter implements it; **it does not mean it was verified against the real venue**. See each venue's verification column, and test with small amounts or a test environment first.

Support can differ per market type inside a venue (funding only on perpetuals, for example): check `HasApi(method, marketType)` and the venue's readme (`exchanges/<name>/`).

Verification levels (as recorded 2026-12-08 in [exg_roadmap.md](exg_roadmap.md) and the venue readmes):

- **testnet/paper trading verified**: orders were placed on the venue's test environment, only within the stated scope. No row claims verification with real money.
- **partly verified**: some authenticated calls were run on a testnet; the main order lifecycle was not.
- **not live-verified**: private and trading code is tested offline only (docs, official SDK vectors, stubs).
- **data only**: read-only source, no trading.

## Crypto: centralized exchanges

| Venue | Markets | Verification | Scope of verification |
| --- | --- | --- | --- |
| [`binance`](../exchanges/binance/readme.md) | spot, margin, USD-M, COIN-M, option | testnet/paper trading verified | Spot testnet only. Futures, leverage, positions, funding not verified. |
| [`okx`](../exchanges/okx/README.md) | spot, margin, swap, futures, option | testnet/paper trading verified | Demo spot only (orders, algo orders, private streams). Derivative trading not verified. |
| [`bybit`](../exchanges/bybit/readme.md) | spot, linear, inverse, option | **not live-verified** | No live private verification recorded. |
| [`bitget`](../exchanges/bitget/readme.md) | spot, USDT-M, USDC-M, COIN-M (see readme) | **not live-verified** | Private API tested against stubs only. |
| [`gate`](../exchanges/gate/readme.md) | spot, USDT perp, BTC perp | testnet/paper trading verified | USDT perp on testnet. Spot fills, hedge mode, unified account, BTC perp not verified. |
| [`kucoin`](../exchanges/kucoin/readme.md) | spot, perp | **not live-verified** | Private REST and streams not verified. |
| [`mexc`](../exchanges/mexc/readme.md) | spot, USDT/coin perp | **not live-verified** | Private REST and streams not verified. No trigger orders. |
| [`htx`](../exchanges/htx/readme.md) | spot, USDT perp; coin perp (partial) | **not live-verified** | Private API not verified; some payloads inferred from ccxt. |
| [`kraken`](../exchanges/kraken/readme.md) | spot, linear futures | **not live-verified** | Private API not verified. |
| [`coinbase`](../exchanges/coinbase/readme.md) | spot | **not live-verified** | Private API not verified against a real account. |
| [`bingx`](../exchanges/bingx/readme.md) | spot, USDT perp | **not live-verified** | Private API not verified; ccxt cross-check incomplete. |
| [`cryptocom`](../exchanges/cryptocom/readme.md) | spot, USD perp and futures | **not live-verified** | Private API not verified; default contract fees are placeholders. |
| [`deribit`](../exchanges/deribit/readme.md) | spot, perp, futures, option | testnet/paper trading verified | Private REST and streams verified on testnet. |
| [`backpack`](../exchanges/backpack/readme.md) | spot, USDC perp | **not live-verified** | Private API checked against docs and stubs only. |

| Venue | Market data | Live market streams | Trading | Account | Account streams | Derivatives | Reference, history and other |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `binance` | candles, tickers, order book | book, candles, trades, mark price | place, cancel, edit | balance, orders, fills, positions, ledger, key permissions | my trades, balance, positions, config | funding rates, set leverage, leverage tiers, margin mode, greeks | candle archive, price-index archive, funding archive, open interest / long-short, OI archive |
| `okx` | candles, tickers, order book | book, candles, trades, mark price | place, cancel, edit | balance, orders, positions, ledger, key permissions | my trades, balance, positions, config | funding rates, set leverage, leverage tiers, margin mode, greeks | - |
| `bybit` | candles, tickers, order book | book, candles, trades, mark price | place, cancel, edit | balance, orders, fills, positions, ledger, key permissions | my trades, balance, positions, config | funding rates, set leverage, leverage tiers, margin mode, greeks | open interest / long-short |
| `bitget` | candles, tickers, order book | book, candles, trades, mark price | place, cancel, edit | balance, orders, fills, positions, ledger | my trades, balance, positions | funding rates, set leverage, leverage tiers, margin mode | - |
| `gate` | candles, tickers, order book | book, candles, trades, mark price | place, cancel, edit | balance, orders, fills, positions, ledger | my trades, balance, positions, config | funding rates, set leverage, leverage tiers, margin mode | - |
| `kucoin` | candles, tickers, order book | book, candles, trades, mark price | place, cancel, edit | balance, orders, fills, positions | my trades, balance, positions | funding rates, set leverage, leverage tiers, margin mode | - |
| `mexc` | candles, tickers, order book | book, candles, trades, mark price | place, cancel, edit | balance, orders, fills, positions | my trades, balance, positions | funding rates, set leverage | - |
| `htx` | candles, tickers, order book | book, candles, trades | place, cancel | balance, orders, fills, positions | my trades, balance, positions, config | funding rates, set leverage | - |
| `kraken` | candles, tickers, order book | book, candles, trades, mark price | place, cancel, edit | balance, orders, fills, positions | my trades, balance, positions | funding rates, set leverage, leverage tiers | - |
| `coinbase` | candles, tickers, order book | book, candles, trades | place, cancel, edit | balance, orders, fills | my trades | - | - |
| `bingx` | candles, tickers, order book | book, candles, trades | place, cancel, edit | balance, orders, fills, positions | my trades, balance, positions, config | funding rates, set leverage, margin mode | - |
| `cryptocom` | candles, tickers, order book | book, candles, trades, mark price | place, cancel, edit | balance, orders, fills, positions | my trades, balance | funding rates | - |
| `deribit` | candles, tickers, order book | book, candles, trades, mark price | place, cancel, edit | balance, orders, fills, positions | my trades, balance | funding rates, greeks | - |
| `backpack` | candles, tickers, order book | book, candles, trades, mark price | place, cancel | balance, orders, fills, positions, ledger | my trades, balance, positions | funding rates | - |

## Crypto: on-chain DEX (wallet / key signing)

| Venue | Markets | Verification | Scope of verification |
| --- | --- | --- | --- |
| [`hyperliquid`](../exchanges/hyperliquid/readme.md) | perp, spot | **not live-verified** | Signing matches official SDK vectors; read-only live smoke tests; no live orders. |
| [`aster`](../exchanges/aster/readme.md) | spot, USDT perp | **not live-verified** | Orders, agent approval, transfers, private streams not verified. |
| [`lighter`](../exchanges/lighter/readme.md) | perp | **not live-verified** | Signing matches official SDK; no order was ever sent. |
| [`paradex`](../exchanges/paradex/readme.md) | perp | partly verified | Testnet login, private reads and stream auth verified; orders not verified. |
| [`extended`](../exchanges/extended/readme.md) | perp | **not live-verified** | Order payloads match official SDK; private API not verified. |
| [`grvt`](../exchanges/grvt/readme.md) | perp | **not live-verified** | Public API verified on testnet; private API not verified. |
| [`edgex`](../exchanges/edgex/readme.md) | perp | **not live-verified** | Signing matches official SDKs; live orders not verified. |
| [`pacifica`](../exchanges/pacifica/readme.md) | perp | **not live-verified** | Signing matches official SDK; private and trading endpoints not verified. |
| [`dydx`](../exchanges/dydx/readme.md) | perp | partly verified | Testnet accepted signed orders/cancels; funded paths (balances, fills, positions) not verified. |

| Venue | Market data | Live market streams | Trading | Account | Account streams | Derivatives | Reference, history and other |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `hyperliquid` | candles, tickers, order book | book, candles, trades, mark price | place, cancel, edit | balance, orders, fills, positions, ledger | my trades, balance, positions, config | funding rates, set leverage, leverage tiers, margin mode | wallet transfers, withdraw, agents |
| `aster` | candles, tickers, order book | book, candles, trades, mark price | place, cancel, edit | balance, orders, fills, positions, ledger, key permissions | my trades, balance, positions, config | funding rates, set leverage, leverage tiers, margin mode | wallet transfers, withdraw, agents |
| `lighter` | candles, tickers, order book | book, candles, trades, mark price | place, cancel, edit | balance, orders, fills, positions | my trades, balance, positions | funding rates, set leverage, leverage tiers | - |
| `paradex` | candles, tickers, order book | book, trades | place, cancel, edit | balance, orders, fills, positions, key permissions | my trades, positions | funding rates | - |
| `extended` | candles, tickers, order book | book, trades, mark price | place, cancel, edit | balance, orders, fills, positions, key permissions | my trades, balance, positions | funding rates | - |
| `grvt` | candles, tickers, order book | book, candles, trades | place, cancel | balance, orders, fills, positions, key permissions | my trades, positions | funding rates | - |
| `edgex` | candles, tickers, order book | book, candles, trades | place, cancel | balance, orders, fills, positions, key permissions | my trades, positions | funding rates | - |
| `pacifica` | candles, tickers, order book | book, candles, trades, mark price | place, cancel, edit | balance, orders, fills, positions, ledger | my trades, balance, positions | funding rates, set leverage, leverage tiers, margin mode | - |
| `dydx` | candles, tickers, order book | book, candles, trades | place, cancel | balance, orders, fills, positions, key permissions | my trades, positions | funding rates | - |

## Stocks and ETFs: brokers

| Venue | Markets | Verification | Scope of verification |
| --- | --- | --- | --- |
| [`alpaca`](../exchanges/alpaca/readme.md) | US | testnet/paper trading verified | Paper account, free IEX data. Paid feeds not verified. |
| [`longbridge`](../exchanges/longbridge/readme.md) | HK, US; A-share quotes | **not live-verified** | Nothing run live. |
| [`tiger`](../exchanges/tiger/readme.md) | US, HK, A-share (Connect), SG | **not live-verified** | Nothing run live; response shapes built from SDK field names. |
| [`webull`](../exchanges/webull/readme.md) | US, HK, JP (REST only) | **not live-verified** | Nothing run live. |
| [`kis`](../exchanges/kis/readme.md) | Korea (KOSPI, KOSDAQ) | **not live-verified** | Only the instrument file download was run live. |
| [`zerodha`](../exchanges/zerodha/readme.md) | India NSE/BSE, NFO/BFO derivatives | **not live-verified** | Only the instrument dump was run live. |
| [`saxo`](../exchanges/saxo/readme.md) | global stocks, forex spot | testnet/paper trading verified | SIM forex orders and streams. Stock quotes/bars and token refresh not verified. |

| Venue | Market data | Live market streams | Trading | Account | Account streams | Reference, history and other |
| --- | --- | --- | --- | --- | --- | --- |
| `alpaca` | candles, tickers, order book | book, candles, trades | place, cancel, edit | balance, orders, positions | my trades | calendar, corporate actions |
| `longbridge` | candles, tickers, order book | book, trades | place, cancel, edit | balance, orders, fills, positions | my trades | calendar |
| `tiger` | candles, tickers, order book | - | place, cancel, edit | balance, orders, positions | - | calendar, corporate actions |
| `webull` | candles, tickers, order book | - | place, cancel, edit | balance, orders, positions | - | - |
| `kis` | candles, tickers, order book | book, trades | place, cancel, edit | balance, orders, positions | my trades | calendar |
| `zerodha` | candles, tickers, order book | book | place, cancel, edit | balance, orders, positions | my trades | - |
| `saxo` | candles, tickers, order book | book | place, cancel, edit | balance, orders, positions | my trades, balance | calendar |

## Futures

| Venue | Markets | Verification | Scope of verification |
| --- | --- | --- | --- |
| [`tradovate`](../exchanges/tradovate/readme.md) | CME and other US futures | **not live-verified** | Only handshake and bad-credential replies were run live. |
| [`tqsdk`](../exchanges/tqsdk/readme.md) | China futures and options | **not live-verified** | Tested against a fake server only. |
| [`china`](../exchanges/china/readme.md) | China futures rules (local, no network) | local only | Local instrument, fee and margin rules; no quotes, no orders. |

| Venue | Market data | Live market streams | Trading | Account | Account streams | Derivatives | Reference, history and other |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `tradovate` | candles, tickers, order book | book, candles | place, cancel, edit | balance, orders, fills, positions, key permissions | my trades, balance, positions | - | contract chain |
| `tqsdk` | candles, tickers, order book | book, candles | place, cancel | balance, orders, positions | my trades, balance, positions | - | calendar, contract chain |
| `china` | - | - | - | - | - | leverage tiers | - |

## Forex and CFD

| Venue | Markets | Verification | Scope of verification |
| --- | --- | --- | --- |
| [`oanda`](../exchanges/oanda/readme.md) | forex, metals, CFD | **not live-verified** | Nothing run live. |
| [`ctrader`](../exchanges/ctrader/readme.md) | forex, CFD (any cTrader broker) | **not live-verified** | Only public endpoints run live; account and trading paths use a fake server. |
| [`ig`](../exchanges/ig/readme.md) | forex, CFD | **not live-verified** | Only the bad-key reply was run live. |

| Venue | Market data | Live market streams | Trading | Account | Account streams | Reference, history and other |
| --- | --- | --- | --- | --- | --- | --- |
| `oanda` | candles, tickers, order book | book | place, cancel, edit | balance, orders, fills, positions, ledger | my trades, balance | swap rates |
| `ctrader` | candles, tickers, order book | book, candles | place, cancel, edit | balance, orders, fills, positions | my trades, balance, positions | calendar, swap rates |
| `ig` | candles, tickers, order book | book | place, cancel, edit | balance, orders, positions | my trades | - |

## Bonds and rates (data only)

| Venue | Markets | Verification | Scope of verification |
| --- | --- | --- | --- |
| [`ustreasury`](../exchanges/ustreasury/readme.md) | US Treasuries, yield curves, FRED series | data only | Public Treasury sources have live tests; FRED not verified with a real key. |

| Venue | Market data | Reference, history and other |
| --- | --- | --- |
| `ustreasury` | candles | bond info, yield curves |

## Data only: stocks and futures

| Venue | Markets | Verification | Scope of verification |
| --- | --- | --- | --- |
| [`massive`](../exchanges/massive/readme.md) | US stocks and ETFs (formerly Polygon) | data only | No authenticated endpoint was run live. |
| [`eodhd`](../exchanges/eodhd/readme.md) | global end-of-day stocks, ETFs, indices | data only | Bars, quotes, corporate actions, fundamentals run with the demo token; catalog and calendar not. |
| [`tushare`](../exchanges/tushare/readme.md) | China A-shares, ETFs, indices | data only | Nothing run live. |
| [`databento`](../exchanges/databento/readme.md) | futures history | data only | Only the bad-key reply was run live. |

| Venue | Market data | Live market streams | Reference, history and other |
| --- | --- | --- | --- |
| `massive` | candles, tickers, order book | book, candles, trades | calendar, corporate actions, fundamentals |
| `eodhd` | candles, tickers | - | calendar, corporate actions, adjustment factors, fundamentals |
| `tushare` | candles, tickers | - | calendar, corporate actions, adjustment factors, fundamentals, daily price limits, index constituents, sector members, risk-warning periods |
| `databento` | candles | - | contract chain, settlement prices |

## Credentials and test environments

Credential names are the option keys (`banexg.Opt*`). Some venues take more (account ids, broker names...): run `bex.Describe(name)` and read the venue readme.
`Test environment` is what `banexg.OptEnv: "test"` selects. `none` without further text means requests fail with `CodeSandboxNotSupport` or the constructor rejects it, except for data-only sources (`n/a`), which have no test environment.

| Venue | Credentials | Test environment |
| --- | --- | --- |
| `binance` | ApiKey, ApiSecret | spot testnet, futures demo |
| `okx` | ApiKey, Password, ApiSecret | demo |
| `bybit` | ApiKey, ApiSecret | testnet; `demo` |
| `bitget` | ApiKey, Password, ApiSecret | demo |
| `gate` | ApiKey, ApiSecret | testnet (spot, USDT perp) |
| `kucoin` | ApiKey, Password, ApiSecret | none (error) |
| `mexc` | ApiKey, ApiSecret | none (error) |
| `htx` | ApiKey, ApiSecret | none (error) |
| `kraken` | ApiKey, ApiSecret | futures demo only |
| `coinbase` | ApiKey, ApiSecret | static mock sandbox |
| `bingx` | ApiKey, ApiSecret | VST simulation |
| `cryptocom` | ApiKey, ApiSecret | UAT sandbox |
| `deribit` | ApiKey, ApiSecret | testnet |
| `backpack` | ApiKey, ApiSecret | none |
| `hyperliquid` | ApiSecret, ApiKey (account) | testnet |
| `aster` | ApiSecret, ApiKey (optional) | testnet |
| `lighter` | ApiSecret, UID (or ApiKey = L1 address) | testnet |
| `paradex` | ApiSecret | testnet |
| `extended` | ApiKey, ApiSecret | Sepolia testnet |
| `grvt` | ApiKey, ApiSecret, UID | testnet |
| `edgex` | ApiKey, Password, ApiSecret, UID | none (orders are real) |
| `pacifica` | ApiSecret, ApiKey (account, optional; alone read only) | testnet |
| `dydx` | ApiSecret (or ApiKey = address, read only) | testnet |
| `alpaca` | ApiKey, ApiSecret | paper |
| `longbridge` | ApiKey, Token | no sandbox host: `test` is rejected; use a paper account's credentials |
| `tiger` | ApiKey, ApiSecret | none (paper account on the live gateway) |
| `webull` | ApiKey, ApiSecret | sandbox (US, HK) |
| `kis` | ApiKey, ApiSecret | VTS paper |
| `zerodha` | ApiKey | none |
| `saxo` | Token | SIM |
| `tradovate` | ApiKey, Password | demo |
| `tqsdk` | ApiKey, ApiSecret | simulated account |
| `china` | none | n/a |
| `oanda` | ApiKey | practice |
| `ctrader` | ApiKey, ApiSecret, Token | demo |
| `ig` | ApiKey, Password | demo |
| `ustreasury` | ApiKey (FRED only) | n/a |
| `massive` | ApiKey | n/a |
| `eodhd` | ApiKey | n/a |
| `tushare` | ApiKey | n/a |
| `databento` | ApiKey | n/a |

## Not supported yet

Planned (crypto): upbit, bitfinex, whitebit, bitunix, deepcoin, phemex, woox, bitstamp. On hold: futu, ibkr (need a local gateway), CTP (C++ library only), MetaApi, direct A-share live trading. See [exg_roadmap.md](exg_roadmap.md).
