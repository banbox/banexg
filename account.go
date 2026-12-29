package banexg

import (
	"fmt"
	"maps"
	"math"
	"strings"
	"sync"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
	"github.com/banbox/bntp"
	"github.com/shopspring/decimal"
)

func (e *Exchange) PopAccName(params map[string]interface{}) string {
	name := e.GetAccName(params)
	delete(params, ParamAccount)
	return name
}

// GetAccName returns ParamAccount, else the default account. A value that is not a name gives one that GetAccount
// rejects, so a bad selector never trades on the default account.
func (e *Exchange) GetAccName(params map[string]interface{}) string {
	name, err := utils.StrictMapVal(params, ParamAccount, e.DefAccName)
	if err != nil {
		return fmt.Sprintf("<%s of type %T>", ParamAccount, params[ParamAccount])
	}
	return name
}

// AccountOpt is an option that belongs to one account (a vault address, a key slot): the value on the account entry
// of OptAccCreds, else the top level option. nil when neither has a non-empty one.
func (e *Exchange) AccountOpt(accID, key string) interface{} {
	if acc, err := e.GetAccount(accID); err == nil && acc.LockData != nil {
		acc.LockData.Lock()
		val := acc.Data[key]
		acc.LockData.Unlock()
		if val != nil && val != "" {
			return val
		}
	}
	if val := e.Options[key]; val != "" {
		return val
	}
	return nil
}

func (e *Exchange) GetAccount(id string) (*Account, *errs.Error) {
	isCmd := strings.HasPrefix(id, ":")
	if id == "" || isCmd {
		if e.DefAccName != "" {
			id = e.DefAccName
		} else if len(e.Accounts) == 1 || id == ":first" {
			for key := range e.Accounts {
				id = key
				break
			}
			if len(e.Accounts) == 1 {
				e.DefAccName = id
			}
		} else {
			return nil, errs.NewMsg(errs.CodeAccKeyError, "ParamAccount or DefAccName must be specified")
		}
	}
	acc, ok := e.Accounts[id]
	if !ok {
		return nil, errs.NewMsg(errs.CodeAccKeyError, "Account key invalid: %s", id)
	}
	return acc, nil
}

// CurLeverage returns the cached current leverage of symbol on the account ("" = default), 0 when unknown.
func (e *Exchange) CurLeverage(account, symbol string) int {
	acc, err := e.GetAccount(account)
	if err != nil || acc.LockLeverage == nil {
		return 0
	}
	acc.LockLeverage.Lock()
	defer acc.LockLeverage.Unlock()
	return acc.Leverages[symbol]
}

// SetCurLeverage caches the current leverage of symbol on the account (rounded); unknown accounts are ignored.
func (e *Exchange) SetCurLeverage(account, symbol string, leverage float64) {
	acc, err := e.GetAccount(account)
	if err != nil || acc.LockLeverage == nil {
		return
	}
	acc.LockLeverage.Lock()
	defer acc.LockLeverage.Unlock()
	if acc.Leverages == nil {
		acc.Leverages = map[string]int{}
	}
	acc.Leverages[symbol] = int(math.Round(leverage))
}

func (e *Exchange) GetAccountCreds(id string) (string, *Credential, *errs.Error) {
	acc, err := e.GetAccount(id)
	if err != nil {
		return id, nil, err
	}
	if acc.Creds != nil {
		err = acc.Creds.CheckFilled(e.CredKeys)
		if err != nil {
			return acc.Name, nil, err
		}
		return acc.Name, acc.Creds, nil
	}
	return acc.Name, nil, errs.NewMsg(errs.CodeCredsRequired, "Creds not exits")
}

// CheckRiskyAllowed 检查当前账户是否允许执行危险操作
// 如果api.Risky为true且账户NoTrade为true，返回错误
func (e *Exchange) CheckRiskyAllowed(api *Entry, accID string) *errs.Error {
	if !api.Risky {
		return nil
	}
	return e.CheckNoTrade(accID, api.Path)
}

// CheckNoTrade rejects trading operations (what names the operation) of a read-only (NoTrade) account.
// HTTP adapters get it through CheckRiskyAllowed in Sign; adapters whose orders do not pass Sign call it directly.
func (e *Exchange) CheckNoTrade(accID, what string) *errs.Error {
	acc, err := e.GetAccount(accID)
	if err != nil {
		return err
	}
	if acc.NoTrade {
		return errs.NewMsg(errs.CodeNoTrade, "risky operation forbidden: %s", what)
	}
	return nil
}

// parseOptCreds builds the accounts from the options. Every value that selects an account or makes it read-only
// must have a usable type: falling back to a default could trade an account that must not.
func (e *Exchange) parseOptCreds() *errs.Error {
	e.Accounts = make(map[string]*Account)
	readOnly, err := parseNoTrade(e.Options)
	if err != nil {
		return err
	}
	var creds map[string]map[string]interface{}
	switch val := e.Options[OptAccCreds].(type) {
	case nil:
	case map[string]map[string]interface{}:
		creds = val
	case map[string]interface{}: // decoded json/yaml
		creds = make(map[string]map[string]interface{}, len(val))
		for name, item := range val {
			cred, ok := item.(map[string]interface{})
			if !ok {
				return errs.NewMsg(errs.CodeParamInvalid, "%s[%s] should be a map, got %T", OptAccCreds, name, item)
			}
			creds[name] = cred
		}
	default:
		return errs.NewMsg(errs.CodeParamInvalid, "%s should be a map of accounts, got %T", OptAccCreds, val)
	}
	if creds != nil {
		for name, cred := range creds {
			if e.Accounts[name], err = newAccount(name, cred); err != nil {
				return err
			}
			e.Accounts[name].NoTrade = e.Accounts[name].NoTrade || readOnly
		}
		e.DefAccName, err = utils.StrictMapVal(e.Options, OptAccName, "")
		return err
	}
	cred := map[string]interface{}{}
	for _, key := range credOpts {
		val, err := utils.StrictMapVal(e.Options, key, "")
		if err != nil {
			return err
		}
		if val != "" {
			cred[key] = val
		}
	}
	if len(cred) > 0 {
		e.DefAccName = "default"
		acc, err := newAccount(e.DefAccName, cred)
		if err != nil {
			return err
		}
		acc.NoTrade = readOnly
		e.Accounts[e.DefAccName] = acc
	}
	return nil
}

var credOpts = []string{OptApiKey, OptApiSecret, OptPassword, OptUID, OptToken}

// parseNoTrade reads OptNoTrade: absent is false, anything but a bool or "true"/"false" is an error.
func parseNoTrade(items map[string]interface{}) (bool, *errs.Error) {
	val, ok := items[OptNoTrade]
	if !ok {
		return false, nil
	}
	res, ok := utils.Coerce[bool](val)
	if !ok {
		return false, errs.NewMsg(errs.CodeParamInvalid, "%s should be a bool, got %T %v", OptNoTrade, val, val)
	}
	return res, nil
}

func newAccount(name string, cred map[string]interface{}) (*Account, *errs.Error) {
	var current = map[string]interface{}{}
	maps.Copy(current, cred)
	noTrade, err := parseNoTrade(current)
	if err != nil {
		return nil, err
	}
	var vals = make([]string, len(credOpts))
	for i, key := range credOpts {
		if vals[i], err = utils.StrictMapVal(current, key, ""); err != nil {
			return nil, err
		}
		delete(current, key)
	}
	delete(current, OptNoTrade)
	return &Account{
		Name:         name,
		NoTrade:      noTrade,
		Creds:        &Credential{ApiKey: vals[0], Secret: vals[1], Password: vals[2], UID: vals[3], Token: vals[4]},
		MarPositions: map[string][]*Position{},
		MarBalances:  map[string]*Balances{},
		Leverages:    map[string]int{},
		Data:         current,
		LockBalance:  &sync.Mutex{},
		LockPos:      &sync.Mutex{},
		LockLeverage: &sync.Mutex{},
		LockData:     &sync.Mutex{},
	}, nil
}

type Account struct {
	Name         string
	NoTrade      bool
	Creds        *Credential
	MarPositions map[string][]*Position // marketType: Position List
	MarBalances  map[string]*Balances   // marketType: Balances
	Leverages    map[string]int         // 币种当前的杠杆倍数
	Data         map[string]interface{}
	LockPos      *sync.Mutex
	LockBalance  *sync.Mutex
	LockLeverage *sync.Mutex
	LockData     *sync.Mutex
}

// Credential holds the secrets of one account. UID is an account id, Password a password or passphrase and Token an
// access token; a venue declares the ones it needs in Exchange.CredKeys (field names).
type Credential struct {
	ApiKey   string
	Secret   string
	UID      string
	Password string
	Token    string
}

// Token is an access token a venue issued, reported to OptOnToken after every refresh.
type Token struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    int64 // unix ms, 0 unknown
}

// FuncOnToken is the type of the option OptOnToken.
type FuncOnToken = func(account string, t Token)

type Balances struct {
	TimeStamp      int64
	Free           map[string]float64
	Used           map[string]float64
	Total          map[string]float64
	Assets         map[string]*Asset
	IsolatedAssets map[string]map[string]*Asset // 逐仓账户资产，键是symbol
	Info           *Info
}

type Asset struct {
	Code  string
	Free  float64
	Used  float64
	Total float64
	Debt  float64
	UPol  float64
	// 以下四项是保证金/券商账户的精确口径，场所不提供则为0；Free/Used/Total的含义不变
	Equity      float64 // 净值=现金+未实现盈亏
	Margin      float64 // 已占用保证金
	MarginFree  float64 // 可用保证金
	BuyingPower float64 // 购买力
}

type AccountConfig struct {
	Symbol   string
	Leverage int
}

func (b *Balances) Init() *Balances {
	if b.TimeStamp == 0 {
		b.TimeStamp = bntp.UTCStamp()
	}
	if b.Free == nil {
		b.Free = map[string]float64{}
	}
	if b.Used == nil {
		b.Used = map[string]float64{}
	}
	if b.Total == nil {
		b.Total = map[string]float64{}
	}
	for code, ast := range b.Assets {
		if ast.Total == 0 {
			ast.Total = ast.Used + ast.Free
		}
		b.Free[code] = ast.Free
		b.Used[code] = ast.Used
		b.Total[code] = ast.Total
	}
	return b
}

// UsedFromTotal sets Used = Total - Free, for venues whose Total is the account equity and whose Free is the
// available amount: what is occupied (position and open order margin, locks, unrealized losses) is their difference,
// whichever of them the venue reports. When Free exceeds Total (collateral shared across currencies) the Used
// already set from the venue's margin figures is kept.
func (a *Asset) UsedFromTotal() *Asset {
	if a.Total >= a.Free {
		a.Used = decimal.NewFromFloat(a.Total).Sub(decimal.NewFromFloat(a.Free)).InexactFloat64()
	}
	return a
}

func (a *Asset) IsEmpty() bool {
	return utils.EqualNearly(a.Used+a.Free, 0) && utils.EqualNearly(a.Debt, 0)
}

// MergePositions applies pushed positions to the cached positions of a market type: cached positions with the
// same key are replaced, and a pushed position without contracts is removed. key identifies a position
// (nil: by symbol; hedge mode needs symbol and side).
func (a *Account) MergePositions(marketType string, key func(p *Position) string, pushed []*Position) {
	if key == nil {
		key = func(p *Position) string { return p.Symbol }
	}
	a.LockPos.Lock()
	defer a.LockPos.Unlock()
	replaced := make(map[string]bool, len(pushed))
	for _, p := range pushed {
		replaced[key(p)] = true
	}
	res := make([]*Position, 0, len(a.MarPositions[marketType])+len(pushed))
	for _, p := range a.MarPositions[marketType] {
		if !replaced[key(p)] {
			res = append(res, p)
		}
	}
	for _, p := range pushed {
		if p.Contracts != 0 {
			res = append(res, p)
		}
	}
	a.MarPositions[marketType] = res
}

func (c *Credential) CheckFilled(keys map[string]bool) *errs.Error {
	var requires []string
	if c.ApiKey == "" && keys["ApiKey"] {
		requires = append(requires, "ApiKey")
	}
	if c.Secret == "" && keys["Secret"] {
		requires = append(requires, "Secret")
	}
	if c.UID == "" && keys["UID"] {
		requires = append(requires, "UID")
	}
	if c.Password == "" && keys["Password"] {
		requires = append(requires, "Password")
	}
	if c.Token == "" && keys["Token"] {
		requires = append(requires, "Token")
	}
	if len(requires) > 0 {
		return errs.NewMsg(errs.CodeCredsRequired, "credential required %v", requires)
	}
	return nil
}

// NormalizeMarginMode returns MarginCross or MarginIsolated for a user supplied mode
// (case insensitive; "crossed" and "isolated_margin" style aliases accepted).
func NormalizeMarginMode(mode string) (string, *errs.Error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case MarginCross, "crossed", "regular_margin":
		return MarginCross, nil
	case MarginIsolated, "isolated_margin":
		return MarginIsolated, nil
	}
	return "", errs.NewMsg(errs.CodeParamInvalid, "invalid margin mode: %q, expect cross or isolated", mode)
}

// ErrMarginModeUnsupported is returned when an exchange or market cannot switch margin mode.
func ErrMarginModeUnsupported(exgName, reason string) *errs.Error {
	return errs.NewMsg(errs.CodeNotSupport, "%s SetMarginMode unsupported: %s", exgName, reason)
}
