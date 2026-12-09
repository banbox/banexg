package paradex

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/onchain"
	"github.com/banbox/banexg/onchain/stark"
)

// Private live tests run against the Paradex TESTNET only. They need a throwaway Ethereum key:
//
//	BANEXG_LIVE=1 PARADEX_TEST_ETH_KEY=0x<throwaway key> go test -run TestLivePriv -v ./paradex/
//
// The Stark key and account are derived from it as paradex-py does, the account is onboarded (idempotent)
// and the testnet credits it with test funds. Never use a key that holds real funds.

// grindKey is the starkware key grinding of an EIP-712 signature r value.
func grindKey(seed, limit *big.Int) *big.Int {
	digestMax := new(big.Int).Lsh(big.NewInt(1), 256)
	maxAllowed := new(big.Int).Sub(digestMax, new(big.Int).Mod(digestMax, limit))
	padded := func(x *big.Int) []byte {
		b := x.Bytes()
		if len(b) == 0 {
			b = []byte{0}
		}
		return b
	}
	for i := int64(0); ; i++ {
		sum := sha256.Sum256(append(padded(seed), padded(big.NewInt(i))...))
		k := new(big.Int).SetBytes(sum[:])
		if k.Cmp(maxAllowed) < 0 {
			return k.Mod(k, limit)
		}
	}
}

// deriveStarkKey derives the Stark private key from the signature of the "STARK Key" EIP-712 message.
func deriveStarkKey(w *onchain.Wallet, l1ChainID int64) (*big.Int, error) {
	td := &onchain.TypedData{
		Types: map[string][]onchain.Field{
			"EIP712Domain": {{Name: "name", Type: "string"}, {Name: "version", Type: "string"}, {Name: "chainId", Type: "uint256"}},
			"Constant":     {{Name: "action", Type: "string"}},
		},
		PrimaryType: "Constant",
		Domain:      map[string]interface{}{"name": "Paradex", "version": "1", "chainId": l1ChainID},
		Message:     map[string]interface{}{"action": "STARK Key"},
	}
	sig, err := w.SignTypedData(td)
	if err != nil {
		return nil, err
	}
	r, _ := new(big.Int).SetString(sig.R[2:], 16)
	return grindKey(r, stark.Order), nil
}

// liveAccount is a testnet account derived from PARADEX_TEST_ETH_KEY.
type liveAccount struct {
	ethAddr string
	secret  string // hex stark private key
	uid     string // hex account address
}

// onboardTestnet derives the stark account of the eth key and onboards it on the testnet.
func onboardTestnet(e *Paradex, ethKey string) (*liveAccount, error) {
	w, err := onchain.NewWallet(ethKey)
	if err != nil {
		return nil, err
	}
	var cfg struct {
		L1ChainID       string `json:"l1_chain_id"`
		StarknetChainID string `json:"starknet_chain_id"`
	}
	if perr := e.publicGet("system/config", nil, &cfg); perr != nil {
		return nil, perr
	}
	l1, _ := strconv.ParseInt(cfg.L1ChainID, 10, 64)
	priv, err := deriveStarkKey(w, l1)
	if err != nil {
		return nil, err
	}
	pub, err := stark.PublicKey(priv)
	if err != nil {
		return nil, err
	}
	pubHex := "0x" + pub.Text(16)
	var ob Onboarding
	query := map[string]interface{}{"account_signer_type": "starknet", "public_key": pubHex}
	if perr := e.publicGet("onboarding", query, &ob); perr != nil {
		return nil, perr
	}
	addr, perr := parseFelt(ob.Address, "address")
	if perr != nil {
		return nil, perr
	}
	acc := &liveAccount{ethAddr: onchain.ChecksumAddress(w.Address()), secret: "0x" + priv.Text(16), uid: "0x" + addr.Text(16)}
	if ob.Exists {
		return acc, nil
	}
	chain, perr := e.chainID()
	if perr != nil {
		return nil, perr
	}
	td := typedData(chain, "Constant", []stark.Field{{Name: "action", Type: "felt"}}, map[string]interface{}{"action": "Onboarding"})
	sig, err := signTyped(td, addr, priv)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]string{"public_key": pubHex})
	req, _ := http.NewRequest(http.MethodPost, e.GetHost(HostApi)+"/onboarding", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("PARADEX-ETHEREUM-ACCOUNT", acc.ethAddr)
	req.Header.Set("PARADEX-STARKNET-ACCOUNT", acc.uid)
	req.Header.Set("PARADEX-STARKNET-SIGNATURE", sig)
	// a new account carries a signed proof that the wallet is its parent (EIP-4361 message, EIP-191 signature)
	now := time.Now().UTC()
	nonce := make([]byte, 16)
	_, _ = rand.Read(nonce)
	siwe := fmt.Sprintf("app.testnet.paradex.trade wants you to sign in with your Ethereum account:\n%s\n\nLink this wallet as the parent of Paradex account 0x%s on %s\n\nURI: https://app.testnet.paradex.trade\nVersion: 1\nChain ID: %d\nNonce: %x\nIssued At: %s\nExpiration Time: %s",
		acc.ethAddr, addr.Text(16), cfg.StarknetChainID, l1, nonce, now.Format("2006-01-02T15:04:05Z"), now.Add(5*time.Minute).Format("2006-01-02T15:04:05Z"))
	digest := onchain.Keccak256([]byte(fmt.Sprintf("\x19Ethereum Signed Message:\n%d%s", len(siwe), siwe)))
	req.Header.Set("PARADEX-PARENT-SIWE-MESSAGE", base64.StdEncoding.EncodeToString([]byte(siwe)))
	req.Header.Set("PARADEX-PARENT-SIGNATURE", w.SignHash(digest).Hex())
	rsp, err := e.HttpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer rsp.Body.Close()
	data, _ := io.ReadAll(rsp.Body)
	if rsp.StatusCode >= 300 {
		return nil, fmt.Errorf("onboarding HTTP %d: %s", rsp.StatusCode, data)
	}
	return acc, nil
}

// livePrivate builds a testnet exchange with an onboarded throwaway account; skipped without credentials.
func livePrivate(t *testing.T) (*Paradex, *liveAccount) {
	t.Helper()
	banexgtest.LiveOnly(t, "PARADEX_TEST_ETH_KEY") // throwaway testnet key
	pub, err := New(map[string]interface{}{banexg.OptEnv: "test"})
	if err != nil {
		t.Fatal(err)
	}
	var acc *liveAccount
	var oerr error
	for i := 0; i < 2; i++ { // one retry for transient failures
		if acc, oerr = onboardTestnet(pub, os.Getenv("PARADEX_TEST_ETH_KEY")); oerr == nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if oerr != nil {
		t.Fatalf("onboarding: %v", oerr)
	}
	exg, err := New(map[string]interface{}{banexg.OptEnv: "test", banexg.OptApiSecret: acc.secret, banexg.OptUID: acc.uid})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = exg.Close() })
	t.Logf("account %s (eth %s)", acc.uid, acc.ethAddr)
	return exg, acc
}

// isDeployed reports whether the account contract is deployed: the testnet refuses orders before that.
func isDeployed(e *Paradex) (bool, error) {
	if e.Apis["accountInfo"] == nil {
		e.Apis["accountInfo"] = &banexg.Entry{Path: "account/info", Host: HostApi, Method: "GET", Cost: 4, More: map[string]interface{}{"auth": true}}
	}
	text, err := e.callPrivate("accountInfo", map[string]interface{}{})
	if err != nil {
		return false, err
	}
	var out struct {
		Results []struct {
			IsDeployed bool `json:"is_deployed"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil || len(out.Results) == 0 {
		return false, fmt.Errorf("account info: %s", text)
	}
	return out.Results[0].IsDeployed, nil
}

// liveFunded is livePrivate that also needs an account that can trade; skipped while the account waits for
// its first deposit (the test funds of the testnet may arrive late or need the web app, see readme.md).
func liveFunded(t *testing.T) *Paradex {
	t.Helper()
	exg, _ := livePrivate(t)
	ok, err := isDeployed(exg)
	if err != nil {
		t.Fatal(err)
	}
	bal, berr := exg.FetchBalance(nil)
	if berr != nil {
		t.Fatal(berr)
	}
	if !ok || bal.Assets["USDC"] == nil || bal.Assets["USDC"].Free < 100 {
		t.Skipf("account is not funded yet (deployed=%v): deposit testnet USDC first", ok)
	}
	return exg
}

func TestLivePriv_Auth(t *testing.T) {
	exg, _ := livePrivate(t)
	jwt, err := exg.jwt("")
	if err != nil || jwt == "" {
		t.Fatalf("jwt: %v", err)
	}
	if exp := jwtExpiry(jwt); time.Until(exp) <= 0 || time.Until(exp) > 10*time.Minute {
		t.Fatalf("unexpected jwt expiry %v", exp)
	}
	a, _ := exg.account("")
	// a token the server rejects is renewed once and the call repeated
	exg.tokens.Store(a.name, &token{jwt: "bad.token.sig", expire: time.Now().Add(time.Hour)})
	if _, err := exg.FetchPositions(nil, nil); err != nil {
		t.Fatalf("call after 401: %v", err)
	}
	if v, _ := exg.tokens.Load(a.name); v.(*token).jwt == "bad.token.sig" {
		t.Fatal("token was not renewed after 401")
	}
	// a token that is about to expire is replaced before the call
	cur, _ := exg.tokens.Load(a.name)
	exg.tokens.Store(a.name, &token{jwt: cur.(*token).jwt, expire: time.Now().Add(10 * time.Second)})
	if next, err := exg.jwt(""); err != nil || next == cur.(*token).jwt {
		t.Fatalf("near expiry token not renewed: %v", err)
	}
}

// codeOf returns the error code, -1 for nil.
func codeOf(err *errs.Error) int {
	if err == nil {
		return -1
	}
	return err.Code
}

func TestLivePriv_Errors(t *testing.T) {
	exg, _ := livePrivate(t)
	if _, err := exg.CancelOrder("123456789", btc, nil); codeOf(err) != errs.CodeOrderNotFound {
		t.Fatalf("cancel missing order: %v", err)
	}
	if _, err := exg.CancelOrder("", btc, map[string]interface{}{banexg.ParamClientOrderId: "no-such-cid"}); codeOf(err) != errs.CodeOrderNotFound {
		t.Fatalf("cancel missing client id: %v", err)
	}
	if _, err := exg.FetchOrder(btc, "123456789", nil); codeOf(err) != errs.CodeOrderNotFound {
		t.Fatalf("fetch missing order: %v", err)
	}
	if _, err := exg.CreateOrder(btc, banexg.OdTypeLimit, banexg.OdSideBuy, 0.0000001, 30000, nil); codeOf(err) != errs.CodePrecisionViolation {
		t.Fatalf("amount below min: %v", err)
	}
	if ok, _ := isDeployed(exg); !ok {
		// an account that was not activated by its first deposit is refused with NOT_ONBOARDED
		_, err := exg.CreateOrder(btc, banexg.OdTypeLimit, banexg.OdSideBuy, 0.001, 30000, nil)
		if codeOf(err) != errs.CodeAccountRestricted {
			t.Fatalf("order of an inactive account: %v", err)
		}
	}
}

// waitFor polls cond until true or the timeout.
func waitFor(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(timeout); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timeout waiting for %s", what)
}

// TestLivePriv_Trading places the smallest orders on the testnet: a resting limit order (query, edit, cancel),
// then a market buy and the reducing sell, with the private streams watched all along.
func TestLivePriv_Trading(t *testing.T) {
	exg := liveFunded(t)
	fills, err := exg.WatchMyTrades(nil)
	if err != nil {
		t.Fatal(err)
	}
	poss, err := exg.WatchPositions(nil)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := exg.GetMarket(btc)
	tk, err := exg.FetchTicker(btc, nil)
	if err != nil || tk.Bid <= 0 {
		t.Fatalf("ticker: %v", err)
	}
	amt := m.Limits.Amount.Min
	for amt*tk.Last < m.Limits.Cost.Min*1.5 { // above the min notional
		amt += m.Precision.Amount
	}
	// resting limit order far below the market
	far := tk.Bid * 0.7
	od, perr := exg.CreateOrder(btc, banexg.OdTypeLimit, banexg.OdSideBuy, amt, far, map[string]interface{}{banexg.ParamClientOrderId: "banexg" + strconv.FormatInt(time.Now().Unix(), 10)})
	if perr != nil {
		t.Fatalf("create limit: %v", perr)
	}
	t.Logf("limit order %s status=%s", od.ID, od.Status)
	got, perr := exg.FetchOrder(btc, od.ID, nil)
	if perr != nil || got.Status != banexg.OdStatusOpen || got.Amount != amt {
		t.Fatalf("fetch order: %v %+v", perr, got)
	}
	open, perr := exg.FetchOpenOrders(btc, 0, 0, nil)
	if perr != nil || !slices.ContainsFunc(open, func(o *banexg.Order) bool { return o.ID == od.ID }) {
		t.Fatalf("open orders: %v", perr)
	}
	newPx := far * 0.99
	if _, perr = exg.EditOrder(btc, od.ID, "", amt, newPx, nil); perr != nil {
		t.Fatalf("edit: %v", perr)
	}
	if _, perr = exg.CancelOrder(od.ID, btc, nil); perr != nil {
		t.Fatalf("cancel: %v", perr)
	}
	waitFor(t, "order canceled", 15*time.Second, func() bool {
		o, err := exg.FetchOrder(btc, od.ID, nil)
		return err == nil && o.Status == banexg.OdStatusCanceled
	})
	// insufficient margin: far beyond the account
	if _, perr = exg.CreateOrder(btc, banexg.OdTypeLimit, banexg.OdSideBuy, 100, far, nil); perr == nil {
		t.Log("oversized order was accepted by the API (rejected asynchronously)")
	} else {
		t.Logf("oversized order: %v", perr)
	}
	// market buy then reducing sell
	buy, perr := exg.CreateOrder(btc, banexg.OdTypeMarket, banexg.OdSideBuy, amt, 0, nil)
	if perr != nil {
		t.Fatalf("market buy: %v", perr)
	}
	select {
	case f := <-fills:
		t.Logf("fill push %+v", f.Trade)
		if f.Symbol != btc || f.Amount <= 0 || f.Price <= 0 {
			t.Fatalf("bad fill push %+v", f)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("no fill push")
	}
	select {
	case ps := <-poss:
		if len(ps) == 0 {
			t.Fatal("empty position push")
		}
		t.Logf("position push %+v", *ps[0])
	case <-time.After(20 * time.Second):
		t.Fatal("no position push")
	}
	waitFor(t, "buy filled", 15*time.Second, func() bool {
		o, err := exg.FetchOrder(btc, buy.ID, nil)
		return err == nil && o.Status == banexg.OdStatusFilled
	})
	trades, perr := exg.FetchMyTrades(btc, 0, 20, nil)
	if perr != nil || !slices.ContainsFunc(trades, func(tr *banexg.MyTrade) bool { return tr.Order == buy.ID }) {
		t.Fatalf("my trades: %v", perr)
	}
	pos, perr := exg.FetchPositions([]string{btc}, nil)
	if perr != nil || len(pos) == 0 || pos[0].Side != banexg.PosSideLong {
		t.Fatalf("positions: %v %v", perr, pos)
	}
	if _, perr = exg.CreateOrder(btc, banexg.OdTypeMarket, banexg.OdSideSell, pos[0].Contracts, 0, map[string]interface{}{banexg.ParamReduceOnly: true}); perr != nil {
		t.Fatalf("close position: %v", perr)
	}
	waitFor(t, "position closed", 15*time.Second, func() bool {
		ps, err := exg.FetchPositions([]string{btc}, nil)
		return err == nil && len(ps) == 0
	})
}
