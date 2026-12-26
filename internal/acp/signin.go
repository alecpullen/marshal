package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/credentials"
	"marshal/internal/credentials/signins"
	"marshal/internal/llm/provider"
	"marshal/internal/oauth"
)

// signInStartTimeout is how long config/sign_in "start" waits for a code or a
// failure before answering.
const signInStartTimeout = 20 * time.Second

// signInStorageMessage is the sentence a storage failure shows: the config
// key that lets this host keep a sign-in.
const signInStorageMessage = `No place can keep this sign-in on this host. Set [credentials] sign_ins = "file" in the config to keep it in a private file.`

// The states ProviderSignIn reports.
const (
	signInOut     = "out"
	signInWaiting = "waiting"
	signInIn      = "in"
	signInFailed  = "failed"
)

// signIns runs the sign-ins this control process was asked for, one for each
// provider name. A sign-in outlives the call that started it and ends with
// the process.
type signIns struct {
	mu     sync.Mutex
	byName map[string]*signInAttempt

	engine func(name string) (*oauth.Engine, error)
	create func(name string) error
	now    func() time.Time
}

// signInAttempt is one provider's sign-in: waiting with a code, signed in, or
// failed with the words to show.
type signInAttempt struct {
	state   string
	device  provider.DeviceCode
	reason  string
	message string
	cancel  context.CancelFunc
	engine  *oauth.Engine
}

func newSignIns(m *ConfigManager) *signIns {
	return &signIns{
		byName: map[string]*signInAttempt{},
		engine: provider.CodexOAuthEngine,
		create: m.createSubscriptionProvider,
		now:    time.Now,
	}
}

// signInManager returns the manager's sign-in runner, creating it lazily for a
// ConfigManager built as a literal in a test.
func (m *ConfigManager) signInManager() *signIns {
	if m.signIns == nil {
		m.signIns = newSignIns(m)
	}
	return m.signIns
}

// SignIn handles config/sign_in. Starting one that is waiting answers the one
// that is waiting, so two screens show the same code.
func (m *ConfigManager) SignIn(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.SignInParams
	if err := decodeParams(params, &p, acpwire.MethodSignIn); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if p.Name == "" {
		return nil, invalidParamsError("%s requires name", acpwire.MethodSignIn)
	}
	s := m.signInManager()
	switch p.Action {
	case "status":
		return s.status(ctx, p.Name)
	case "start":
		return s.start(ctx, m, p.Name)
	case "cancel":
		s.cancel(p.Name)
		return s.status(ctx, p.Name)
	case "sign_out":
		return s.signOut(ctx, p.Name)
	default:
		return nil, invalidParamsError("%s: unknown action %q", acpwire.MethodSignIn, p.Action)
	}
}

// registerSignIn registers config/sign_in on srv. A viewer connection answers
// the lifecycle refusal, as it does for the external-agent methods.
func (m *ConfigManager) registerSignIn(srv *Server, viewer bool) {
	if viewer {
		srv.Handle(acpwire.MethodSignIn, func(context.Context, json.RawMessage) (any, error) {
			return nil, viewerLifecycleRefusal()
		})
		return
	}
	srv.Handle(acpwire.MethodSignIn, m.SignIn)
}

// status reads where one provider's sign-in stands, without renewing anything.
func (s *signIns) status(ctx context.Context, name string) (acpwire.ProviderSignIn, error) {
	s.mu.Lock()
	att := s.byName[name]
	var (
		state   string
		device  provider.DeviceCode
		reason  string
		message string
		engine  *oauth.Engine
	)
	if att != nil {
		state, device, reason, message, engine = att.state, att.device, att.reason, att.message, att.engine
	}
	s.mu.Unlock()

	if engine == nil {
		if e, err := s.engine(name); err == nil {
			engine = e
		}
	}
	view := acpwire.ProviderSignIn{Kept: keptPlace(engine)}
	switch state {
	case signInWaiting:
		view.State = signInWaiting
		view.URL = device.URL
		view.Code = device.Code
		if !device.ExpiresAt.IsZero() {
			view.ExpiresAt = device.ExpiresAt.UTC().Format(time.RFC3339)
		}
		return view, nil
	case signInIn:
		if engine != nil && engine.Store != nil {
			if stored, err := engine.LoadToken(ctx); err == nil && stored != nil {
				view.State = signInIn
				view.Plan = provider.CodexPlan(ctx, engine)
				return view, nil
			}
		}
	}

	if engine != nil && engine.Store != nil {
		if stored, err := engine.LoadToken(ctx); err == nil && stored != nil {
			view.State = signInIn
			view.Plan = provider.CodexPlan(ctx, engine)
			return view, nil
		}
	}
	if state == signInFailed {
		view.State = signInFailed
		view.Reason = reason
		view.Message = message
		return view, nil
	}
	view.State = signInOut
	return view, nil
}

// start begins a sign-in and answers when there is a code or a failure.
func (s *signIns) start(ctx context.Context, m *ConfigManager, name string) (acpwire.ProviderSignIn, error) {
	cfg, err := m.load()
	if err != nil {
		return acpwire.ProviderSignIn{}, serverErrorf("load config: %v", err)
	}
	if pc, ok := cfg.Providers[name]; ok && pc.Auth != "oauth" {
		return acpwire.ProviderSignIn{}, invalidParamsError(
			"provider %q already exists and does not use a subscription sign-in", name)
	}

	s.mu.Lock()
	if att := s.byName[name]; att != nil && att.state == signInWaiting {
		engine := att.engine
		s.mu.Unlock()
		view, _ := s.status(ctx, name)
		view.Kept = keptPlace(engine)
		return view, nil
	}
	s.mu.Unlock()

	engine, err := s.engine(name)
	if err != nil {
		if isStorageSignInError(err) {
			return acpwire.ProviderSignIn{State: signInFailed, Reason: "storage", Message: signInStorageMessage}, nil
		}
		return acpwire.ProviderSignIn{}, serverErrorf("open sign-in: %v", err)
	}
	if place, err := takesPlace(engine); err != nil || place == signins.Nowhere {
		return acpwire.ProviderSignIn{
			State: signInFailed, Reason: "storage", Message: signInStorageMessage, Kept: keptPlace(engine),
		}, nil
	}

	runCtx, cancel := context.WithCancel(context.Background())
	att := &signInAttempt{state: signInWaiting, cancel: cancel, engine: engine}
	codeCh := make(chan struct{})
	doneCh := make(chan struct{})
	var codeOnce sync.Once

	s.mu.Lock()
	s.byName[name] = att
	s.mu.Unlock()

	go func() {
		defer close(doneCh)
		err := provider.AuthorizeCodexDevice(runCtx, engine, func(dc provider.DeviceCode) {
			s.mu.Lock()
			if s.byName[name] == att && att.state == signInWaiting {
				att.device = dc
			}
			s.mu.Unlock()
			codeOnce.Do(func() { close(codeCh) })
		})
		if err != nil {
			if runCtx.Err() != nil {
				return
			}
			reason, message := classifySignInError(err)
			s.mu.Lock()
			if s.byName[name] == att {
				att.state = signInFailed
				att.reason = reason
				att.message = message
				att.device = provider.DeviceCode{}
			}
			s.mu.Unlock()
			return
		}
		if createErr := s.create(name); createErr != nil {
			_ = engine.SignOut(context.Background())
			s.mu.Lock()
			if s.byName[name] == att {
				att.state = signInFailed
				att.reason = "storage"
				att.message = fmt.Sprintf("The sign-in was approved but the provider could not be saved: %v", createErr)
				att.device = provider.DeviceCode{}
			}
			s.mu.Unlock()
			return
		}
		s.mu.Lock()
		if s.byName[name] == att {
			att.state = signInIn
			att.device = provider.DeviceCode{}
		}
		s.mu.Unlock()
	}()

	timer := time.NewTimer(signInStartTimeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return acpwire.ProviderSignIn{}, ctx.Err()
	case <-timer.C:
		s.cancel(name)
		view, _ := s.status(context.Background(), name)
		view.State = signInFailed
		view.Reason = "network"
		view.Message = "This host could not reach ChatGPT"
		return view, nil
	case <-doneCh:
		return s.status(ctx, name)
	case <-codeCh:
		select {
		case <-doneCh:
			return s.status(ctx, name)
		default:
		}
		return s.status(ctx, name)
	}
}

// cancel ends a waiting sign-in and clears a failed one. A signed-in provider
// is left alone.
func (s *signIns) cancel(name string) {
	s.mu.Lock()
	att := s.byName[name]
	if att == nil || att.state == signInIn {
		s.mu.Unlock()
		return
	}
	delete(s.byName, name)
	cancel := att.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// signOut cancels a waiting sign-in, removes the stored tokens and leaves the
// provider configured.
func (s *signIns) signOut(ctx context.Context, name string) (acpwire.ProviderSignIn, error) {
	s.cancel(name)
	s.mu.Lock()
	att := s.byName[name]
	engine := (*oauth.Engine)(nil)
	if att != nil {
		engine = att.engine
		delete(s.byName, name)
	}
	s.mu.Unlock()
	if engine == nil {
		e, err := s.engine(name)
		if err != nil {
			if isStorageSignInError(err) {
				return acpwire.ProviderSignIn{State: signInFailed, Reason: "storage", Message: signInStorageMessage}, nil
			}
			return acpwire.ProviderSignIn{}, serverErrorf("open sign-in: %v", err)
		}
		engine = e
	}
	if err := engine.SignOut(ctx); err != nil {
		return acpwire.ProviderSignIn{}, serverErrorf("sign out: %v", err)
	}
	return s.status(ctx, name)
}

// createSubscriptionProvider writes the provider a completed sign-in leaves
// behind, when it is not there yet, through CreateProvider's own path.
func (m *ConfigManager) createSubscriptionProvider(name string) error {
	cfg, err := m.load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if pc, ok := cfg.Providers[name]; ok {
		if pc.Auth == "oauth" {
			return nil
		}
		return fmt.Errorf("provider %q already exists", name)
	}
	tpl, ok := provider.Lookup("openai-codex")
	if !ok {
		return errors.New("openai-codex template is missing")
	}
	params := acpwire.CreateProviderParams{
		Name:              name,
		Type:              tpl.Type,
		BaseURL:           tpl.BaseURL,
		ToolCalling:       tpl.ToolCalling,
		Template:          tpl.ID,
		Auth:              tpl.Auth,
		StructuredOutput:  tpl.StructuredOutput,
		TemperatureLocked: tpl.TemperatureLocked,
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	if _, err := m.CreateProvider(context.Background(), raw); err != nil {
		// A concurrent create may have won; if the provider now exists with
		// the subscription's auth, that is the state we wanted.
		if cfg, loadErr := m.load(); loadErr == nil {
			if pc, ok := cfg.Providers[name]; ok && pc.Auth == "oauth" {
				return nil
			}
		}
		return err
	}
	return nil
}

// classifySignInError turns a failed sign-in into the wire's reason and a
// sentence to show.
func classifySignInError(err error) (reason, message string) {
	switch {
	case errors.Is(err, provider.ErrDeviceCodeExpired):
		return "expired", "The sign-in code ran out"
	case errors.Is(err, provider.ErrDeviceCodeRefused):
		return "refused", "ChatGPT refused the sign-in"
	case errors.Is(err, provider.ErrDeviceCodeUnavailable):
		return "unavailable", "ChatGPT did not offer a sign-in code"
	case isStorageSignInError(err):
		return "storage", signInStorageMessage
	default:
		return "network", "This host could not reach ChatGPT"
	}
}

func isStorageSignInError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, credentials.ErrKeyringUnavailable) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "oauth: write tokens") || strings.Contains(msg, "open subscription sign-in store")
}

// takesPlace asks the engine's store where a new sign-in would go.
func takesPlace(engine *oauth.Engine) (signins.Place, error) {
	if engine == nil || engine.Store == nil {
		return signins.Nowhere, credentials.ErrKeyringUnavailable
	}
	taker, ok := engine.Store.(interface{ Takes() (signins.Place, error) })
	if !ok {
		return signins.Nowhere, nil
	}
	return taker.Takes()
}

// keptPlace says where a sign-in is, or would go, as the wire's word.
func keptPlace(engine *oauth.Engine) string {
	if engine == nil || engine.Store == nil {
		return ""
	}
	place, err := takesPlace(engine)
	if err != nil {
		return ""
	}
	if wherer, ok := engine.Store.(interface {
		Where(string) (signins.Place, error)
	}); ok {
		key := engine.StorageKey
		if key == "" {
			key = "marshal:mcp:" + engine.ServerURL
		}
		if p, err := wherer.Where(key); err == nil && p != signins.Nowhere {
			place = p
		}
	}
	switch place {
	case signins.Keychain:
		return "keychain"
	case signins.File:
		return "file"
	default:
		return ""
	}
}
