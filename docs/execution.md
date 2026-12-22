# Optional live execution capabilities

`ExecutionCapability` and `FundingCashCapability` are optional interfaces. They are not part of `Venue` or any bundle; adapters add them only when they really implement them. Consumers must check capability support before starting shared live execution.

`VerifyExecution(ctx, account, currency)` performs read-only account checks and returns an `ExecutionProof`. The Binance implementation supports linear contracts in both position modes: it reads the account's mode and sets `ExecutionProof.TwoSidedPositions` when the account is in hedge (dual-side) mode, so the caller can check that its instruments match the mode (a mode that is not reported fails explicitly). It checks account access, settled currency cash, positions and open orders. Absent snapshots or unproven completeness fail explicitly. `VerifyExecution` itself never switches account modes or submits orders.

## Position mode

`Exchange.PositionModes` (`PositionModeCaps`) declares what a venue supports: `Hedge` (the venue account can trade in hedge mode), `SwitchNeedsFlat` and `SwitchNeedsNoOrders` (the venue refuses a switch while positions or open orders exist). The optional interfaces `PositionModeFetcher.FetchPositionMode` and `PositionModeSetter.SetPositionMode` read and switch the mode (`banexg.PosModeOneWay` / `PosModeHedge`; implemented by binance (and aster), okx and bingx). A refused switch returns `errs.CodePositionModeConflict`; setting the mode the account is already in succeeds. Switching is never done implicitly: only a caller that asks for it. `banexgtest.PositionModeAccount` simulates the Binance order rules of both modes for tests.

Pass `ParamContext` in request parameters to bind supported execution requests to cancellation and deadlines. The adapter removes this transport parameter before encoding venue requests and preserves the caller's parameter map.

Private-stream initialization carries the request context through market loading, authentication and the first WebSocket handshake. Established streams, reconnects and listen-key refreshes use their own lifecycle after initialization. Market loading is serialized by locks (per instance and per shared catalog); cancellation does not interrupt waiting for those locks.

`ParamCompleteOrder` requests cumulative executed quantity, cost, fee and terminal state. Binance combines the order snapshot with paginated executions of USD-M and COIN-M perpetuals and returns an error when it cannot prove completeness; commissions exist only on executions, so a plain order query reports no fee. COIN-M fees are in the margin coin and `Cost` is the face value of the contracts (not verified against a real account; `VerifyExecution` still accepts USD-M only). `banexg.ParamSettledCash` (a neutral hint, ignored by venues without the distinction) requests wallet cash for linear balances rather than margin equity.

`FetchFundingCash` returns settled funding cash for an account, currency and inclusive millisecond range, with stable identifiers and resolved symbols. Binance accepts windows of at most seven days. Pagination and identity checks reject malformed or repeated pages; consumers must supply actual settlement records or explicitly choose a zero-funding policy.

`ExecutionProof` reports the evidence supported by the adapter. The Binance implementation leaves `AuthoritativeNotFound` and `PostOnly` false; callers must not infer these guarantees from a successful verification. A local test pass is not a real-account acceptance result.
