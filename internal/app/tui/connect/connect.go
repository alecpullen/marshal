package connect

import (
	"context"
	"net/url"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/tui/chrome"
	"marshal/internal/app/tui/dock"
	"marshal/internal/app/tui/layout"
	"marshal/internal/app/tui/mcpauth"
	"marshal/internal/app/tui/oauthurl"
	"marshal/internal/app/tui/picker"
	"marshal/internal/app/tui/probe"
	"marshal/internal/app/tui/textfield"
	"marshal/internal/app/tui/theme"
	"marshal/internal/llm/schema"
	"marshal/internal/strutil"
)

// modelValueSep separates provider from model in a picker Value. NUL cannot
// appear in either half, unlike "/" which is common in model IDs
// ("anthropic/claude-sonnet-4").
const modelValueSep = "\x00"

func encodeModelValue(provider, model string) string {
	return provider + modelValueSep + model
}

func decodeModelValue(v string) (provider, model string) {
	if p, m, ok := strings.Cut(v, modelValueSep); ok {
		return p, m
	}
	return "", v
}

func titleStyle() lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(theme.Current().FGDefault)
}
func mutedStyle() lipgloss.Style  { return theme.MutedStyle() }
func hintStyle() lipgloss.Style   { return lipgloss.NewStyle().Foreground(theme.Current().StatusInfo) }
func errStyle() lipgloss.Style    { return lipgloss.NewStyle().Foreground(theme.Current().StatusError) }
func footerStyle() lipgloss.Style { return chrome.TertiaryStyle() }

type step int

const (
	stepPickTemplate step = iota
	stepBaseURL
	stepAPIKey
	stepProbing
	stepPickModel
	stepSummary
	stepRename
	stepDone
	stepCancelled
	stepRemoteGate
	stepOAuthLogin
)

type Opts struct {
	Cfg config.Config
	// Discovered is the host's session-wide model-discovery map, passed by
	// reference so a setup probe lands where /models reads. The host also
	// writes this map when it applies a correlated result before forwarding
	// it to this wizard, so both writers must agree on the same provider key.
	Discovered       map[string][]schema.ModelInfo
	SkipToIntroModel bool
	ScopedProvider   string
	CfgPath          string
	AllProviders     bool
	// OpenBrowser launches the authorization URL during sign-in. Nil keeps
	// the production behavior (mcpauth.OpenBrowser). Tests inject a stub so
	// an executed login command never opens a real browser.
	OpenBrowser func(url string) error
	// Host is the client host the setup probe asks for the provider's model
	// list. A nil host fails that probe.
	Host acpclient.Host
}

type Model struct {
	step             step
	renameReturnStep step
	picker           *picker.Model
	input            textfield.Model
	renameInput      textfield.Model
	title            string
	subtitle         string
	footer           string
	err              string
	template         acpwire.ProviderTemplate
	// templates is the provider catalog the host served at construction. A
	// nil host serves none, so the template step offers only the custom row.
	templates      []acpwire.ProviderTemplate
	providerName   string
	providerCfg    config.ProviderConfig
	models         []schema.ModelInfo
	cfg            config.Config
	discovered     map[string][]schema.ModelInfo
	scopedProvider string
	cfgPath        string
	width          int
	height         int
	probeStart     int64
	// probeGen correlates a setup probe result with the wizard instance and
	// attempt that dispatched it. It increases on every dispatch (including
	// retries) and on skip or cancel, so a late result can never be mistaken
	// for the current attempt's.
	probeGen      uint64
	spinner       int
	modelChosen   string
	remoteEnabled bool
	allProviders  bool
	// skipToIntroModel marks the /models flow: picking a model there is the
	// whole interaction, so it completes without the review summary /connect
	// shows.
	skipToIntroModel bool
	probeErrs        map[string]error
	host             acpclient.Host
	openBrowser      func(url string) error

	// oauthDisplay receives the authorization URL from the running login
	// flow so the panel can show it. nil outside stepOAuthLogin.
	oauthDisplay *oauthDisplay
	// oauthCancel aborts the attempt's context, which is what releases the
	// loopback port the login is listening on. Esc, a closed dock, and a new
	// attempt all use it; nil when no login is in flight.
	oauthCancel context.CancelFunc
	// oauthGen correlates a login result with the attempt that started it.
	// Every attempt advances it and stopOAuth advances it again, so a late
	// completion from an abandoned flow can never advance the wizard.
	oauthGen uint64
	// oauthCode says the current attempt signs in with a device code rather
	// than opening a browser.
	oauthCode bool
	// oauthPage is the paged viewport over the wrapped sign-in link: the
	// full link has to be readable when the browser did not open and no
	// clipboard carries it.
	oauthPage oauthurl.Body
}

func New(opts Opts) *Model {
	ti := textfield.New()
	ti.SetVirtualCursor(true)
	ti.Focus()
	ri := textfield.New()
	ri.SetVirtualCursor(true)
	ri.Focus()
	openBrowser := opts.OpenBrowser
	if openBrowser == nil {
		openBrowser = mcpauth.OpenBrowser
	}
	// The catalog is the host's: reading it once here means every step that
	// offers a template reads the same list the agent side serves.
	var templates []acpwire.ProviderTemplate
	if opts.Host != nil {
		templates = opts.Host.ProviderTemplates()
	}
	m := &Model{
		cfg:            opts.Cfg,
		discovered:     opts.Discovered,
		input:          ti,
		renameInput:    ri,
		scopedProvider: opts.ScopedProvider,
		cfgPath:        opts.CfgPath,
		allProviders:   opts.AllProviders,
		host:           opts.Host,
		templates:      templates,
		openBrowser:    openBrowser,
	}
	if opts.SkipToIntroModel {
		m.skipToIntroModel = true
		enterPickModelStep(m, opts.ScopedProvider)
		return m
	}
	m.enterPickTemplate()
	return m
}

// OpenBrowserFn returns the browser launcher the sign-in flow uses, or nil
// if none was selected (New always selects one).
func (m *Model) OpenBrowserFn() func(url string) error { return m.openBrowser }

// HostForTest returns the client host the wizard holds. It exists for the TUI's
// wiring test; production code reaches the host through the wizard's own calls.
func (m *Model) HostForTest() acpclient.Host { return m.host }

// OAuthGenForTest returns the attempt generation the wizard is waiting on. It
// exists for the TUI's wiring test, which delivers a completion by hand and must
// stamp it the way the login command does.
func (m *Model) OAuthGenForTest() uint64 { return m.oauthGen }

func (m *Model) Init() tea.Cmd { return nil }

func (m *Model) SetSize(w, h int) { m.width, m.height = w, h }

// InputValue returns the active text input's current text.
func (m *Model) InputValue() string { return m.input.Value() }

func (m *Model) Update(msg tea.Msg) (*Model, tea.Cmd) {
	switch msg := msg.(type) {
	case OAuthDoneMsg:
		return m.handleOAuthDone(msg)
	case WizardProbeResult:
		// Only the wizard instance currently waiting on this attempt may act
		// on the result. Validate against *this* receiver: asking the owner
		// would let a replaced wizard's result validate itself.
		if !m.AcceptsWizardProbe(msg) {
			return m, nil
		}
		return m.handleProbeResult(msg.Result)
	case probe.ResultMsg:
		// A raw result reaches this wizard only from the parent's /models
		// discovery. It may refresh the all-provider picker, and nothing else:
		// a setup probe's completion always arrives wrapped in
		// WizardProbeResult, so an untagged result must never drive a wizard
		// step.
		if msg.FieldID != parentModelProbeFieldID {
			return m, nil
		}
		return m.handleProbeResult(msg)
	case picker.PickedMsg:
		return m.handlePickerPicked(msg.Value)
	case picker.CancelledMsg:
		if m.step == stepPickTemplate || m.step == stepPickModel {
			return m, m.cancel()
		}
		m.err = ""
		return m, m.back()
	case TickMsg:
		m.spinner++
		if m.step == stepProbing {
			return m, tick()
		}
		return m, nil
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case tea.PasteMsg:
		switch m.step {
		case stepBaseURL, stepAPIKey:
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			return m, cmd
		case stepRename:
			var cmd tea.Cmd
			m.renameInput, cmd = m.renameInput.Update(msg)
			return m, cmd
		case stepPickTemplate, stepPickModel:
			if m.picker == nil {
				return m, nil
			}
			cmd := m.picker.Update(msg)
			return m, cmd
		}
		return m, nil
	}
	return m, nil
}

// Panel adapts Model to the dock.Panel interface: Model.Update returns
// (*Model, tea.Cmd) for historical reasons but mutates in place.
type Panel struct{ *Model }

func (p Panel) Update(msg tea.Msg) tea.Cmd {
	_, cmd := p.Model.Update(msg)
	return cmd
}

// Sizing keeps the connect wizard docked under the default height cap.
func (p Panel) Sizing() dock.Sizing { return dock.Docked }

// OnClose aborts an in-flight browser login when the dock releases the panel.
// Without it an abandoned sign-in keeps its loopback port for the rest of the
// login timeout, so a second attempt cannot bind it.
func (p Panel) OnClose() {
	if p.Model == nil {
		return
	}
	p.stopOAuth()
}

var _ dock.CloseAware = Panel{}

func (m *Model) View(maxW, maxH int) string {
	// The picker already renders its own gutter-framed panel with a
	// title, hints, and footer; wrapping it in a second chrome.Panel here
	// would stack two gutters and duplicate the footer text.
	if m.picker != nil {
		return m.picker.View(maxW, maxH)
	}
	pw := layout.PanelWidth(maxW)
	var b strings.Builder
	b.WriteString(titleStyle().Render(m.title))
	b.WriteString("\n")
	if m.subtitle != "" {
		b.WriteString(hintStyle().Render(m.subtitle))
		b.WriteString("\n")
	}
	switch m.step {
	case stepProbing:
		b.WriteString(m.renderProbing(pw))
	case stepOAuthLogin:
		prompt := m.oauthPrompt()
		if m.oauthCode || prompt.Code != "" {
			b.WriteString(hintStyle().Render("Waiting for you to approve it"))
			b.WriteString("\n\n")
			if prompt.URL != "" {
				b.WriteString(mutedStyle().Render("Open this page on any device:"))
				b.WriteString("\n")
				b.WriteString(m.renderOAuthURL(prompt.URL, pw, maxH))
				b.WriteString("\n\n")
			} else {
				b.WriteString(mutedStyle().Render("Asking ChatGPT for a code…"))
				b.WriteString("\n")
			}
			if prompt.Code != "" {
				b.WriteString(mutedStyle().Render("Enter this code there:"))
				b.WriteString("\n")
				b.WriteString(titleStyle().Render(prompt.Code))
				b.WriteString("\n")
			}
		} else {
			b.WriteString(hintStyle().Render("Waiting for you to finish signing in…"))
			b.WriteString("\n")
			// The URL is the fallback when the browser did not open (headless
			// session, no xdg-open, a sandboxed terminal). Showing the whole
			// link is not optional: a truncated one cannot be opened.
			if u := prompt.URL; u != "" {
				b.WriteString(mutedStyle().Render("If no browser opened, visit:"))
				b.WriteString("\n")
				b.WriteString(m.renderOAuthURL(u, pw, maxH))
			} else {
				b.WriteString(mutedStyle().Render("Opening your browser…"))
			}
		}
	case stepBaseURL, stepAPIKey:
		b.WriteString(m.renderInput(pw))
	case stepSummary:
		b.WriteString(m.renderSummary(pw))
	case stepRename:
		b.WriteString(m.renderRenameInput(pw))
	}
	if m.err != "" {
		b.WriteString("\n")
		b.WriteString(errStyle().Render(m.err))
	}
	footer := m.footer
	if footer != "" {
		b.WriteString("\n")
		b.WriteString(footerStyle().Render(footer))
	}
	return chrome.Panel("connect", b.String(), pw, min(lipgloss.Height(b.String())+2, maxH), true, theme.Current())
}

func (m *Model) renderInput(pw int) string {
	inner := pw - 2
	line := m.input.View()
	if inner > 0 {
		line = strutil.Truncate(line, inner, false)
	}
	return line
}

func (m *Model) renderRenameInput(pw int) string {
	inner := pw - 2
	line := m.renameInput.View()
	if inner > 0 {
		line = strutil.Truncate(line, inner, false)
	}
	return line
}

// renderOAuthURL renders the sign-in link wrapped to the panel's cell width and
// paged inside the rows the panel has left: the frame's border, the title, the
// subtitle, the waiting line, the lead-in, the copy and cancel hints, the error
// block and its footer all draw rows of their own.
func (m *Model) renderOAuthURL(u string, pw, maxH int) string {
	fixed := 6 // frame border, title, waiting line, lead-in, hint, footer
	if m.subtitle != "" {
		fixed++
	}
	if m.oauthCode {
		fixed += 3
	}
	if m.err != "" {
		fixed += lipgloss.Height(errStyle().Render(m.err))
	}
	viewport := max(maxH-fixed, 0)
	rows, scrollable := m.oauthPage.Render(u, pw-2, viewport)
	hint := "[c] Sign in with a code instead"
	if m.oauthCode {
		hint = "The code is typed on that page"
	}
	if scrollable && viewport <= 1 {
		// A one-row viewport has no room for the position indicator, so the
		// paging keys ride on the hint instead of vanishing.
		hint += " · PgUp/PgDn"
	}
	return strings.Join(append(rows, hintStyle().Render(hint)), "\n")
}

func (m *Model) renderProbing(pw int) string {
	if m.probeStart > 0 && time.Now().Sub(time.Unix(0, m.probeStart)) > 200*time.Millisecond {
		frame := spinnerFrames[m.spinner%len(spinnerFrames)]
		return mutedStyle().Render(frame + " connecting…")
	}
	return mutedStyle().Render("… connecting")
}

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

type DoneMsg struct {
	Provider      string
	Model         string
	ProviderCfg   config.ProviderConfig
	EnabledRemote bool
}

// RefreshMsg is emitted when the user presses ctrl+r in the model
// selection step. It asks the parent to evict the listed providers'
// cached discovery entries and re-probe them.
type RefreshMsg struct {
	Providers []string
}

type CancelledMsg struct{}

type TickMsg struct{}

// OAuthDoneMsg reports the outcome of a browser login attempt. Gen names the
// attempt so a result from an abandoned flow is recognisable as stale.
type OAuthDoneMsg struct {
	Provider string
	Gen      uint64
	Err      error
}

// CopyLinkMsg asks the app shell to copy the complete authorization URL.
type CopyLinkMsg struct{ URL string }

// oauthDisplay is the connect panel's record of the running sign-in's
// prompt: the authorization URL, or the page and code.
type oauthDisplay struct {
	mu     sync.Mutex
	prompt acpclient.LoginPrompt
}

// ShowPrompt records what the sign-in wants the person to do.
func (d *oauthDisplay) ShowPrompt(p acpclient.LoginPrompt) {
	d.mu.Lock()
	d.prompt = p
	d.mu.Unlock()
}

// ShowURL records the browser flow's authorization URL.
func (d *oauthDisplay) ShowURL(u string) {
	d.ShowPrompt(acpclient.LoginPrompt{URL: u})
}

// Prompt returns the latest prompt, or a zero one before it arrives.
func (d *oauthDisplay) Prompt() acpclient.LoginPrompt {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.prompt
}

// URL returns the authorization URL, or "" before it arrives.
func (d *oauthDisplay) URL() string { return d.Prompt().URL }

// oauthLogin runs the browser flow in a tea.Cmd. The agent side blocks on the
// loopback callback, so this Cmd blocks until the user finishes, the caller
// cancels ctx, or the sign-in's own timeout fires.
//
// Preparing the login belongs here rather than in enterOAuthLogin: it talks
// to the agent side and can wait on it, so running it on the Update goroutine
// would freeze the UI for the duration. Both calls share the attempt's ctx,
// so Esc or a closed dock releases the loopback port immediately instead of
// holding it until the timeout.
//
// The URL arrives through show rather than an engine hook: launching a
// browser is a UI concern, so the TUI opens it and then records the URL for
// its panel — the order the engine itself used.
func oauthLogin(ctx context.Context, host acpclient.Host, providerName string, gen uint64, display *oauthDisplay, open func(url string) error) tea.Cmd {
	return oauthLoginWith(ctx, host, providerName, gen, display, open, acpclient.LoginOptions{})
}

// oauthLoginCode runs the code flow in a tea.Cmd: no browser is opened, and
// show records the page and code for the panel.
func oauthLoginCode(ctx context.Context, host acpclient.Host, providerName string, gen uint64, display *oauthDisplay) tea.Cmd {
	return oauthLoginWith(ctx, host, providerName, gen, display, nil, acpclient.LoginOptions{Code: true})
}

func oauthLoginWith(ctx context.Context, host acpclient.Host, providerName string, gen uint64, display *oauthDisplay, open func(url string) error, opts acpclient.LoginOptions) tea.Cmd {
	if open == nil && !opts.Code {
		open = mcpauth.OpenBrowser
	}
	return func() tea.Msg {
		if err := host.PrepareProviderLogin(ctx, providerName); err != nil {
			return OAuthDoneMsg{Provider: providerName, Gen: gen, Err: err}
		}
		err := host.LoginProvider(ctx, providerName, opts, func(prompt acpclient.LoginPrompt) {
			if !opts.Code && prompt.URL != "" {
				_ = open(prompt.URL)
			}
			display.ShowPrompt(prompt)
		})
		return OAuthDoneMsg{Provider: providerName, Gen: gen, Err: err}
	}
}

// oauthLoginTimeout bounds a single browser login. It matches the engine's
// own default loopback timeout so the two do not disagree about when a login
// has been abandoned.
const oauthLoginTimeout = 5 * time.Minute

// oauthCodeLoginTimeout bounds a code sign-in: the code itself lasts fifteen
// minutes from when ChatGPT issues it.
const oauthCodeLoginTimeout = 15 * time.Minute

// hasOAuthDisplay reports whether this session can open a browser for the
// loopback flow. On Linux a session with neither DISPLAY nor WAYLAND_DISPLAY
// cannot, so the sign-in starts with a code instead. Replaced in tests.
var hasOAuthDisplay = defaultHasOAuthDisplay

func defaultHasOAuthDisplay() bool {
	if runtime.GOOS != "linux" {
		return true
	}
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

func tick() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return TickMsg{} })
}

// stopOAuth aborts an in-flight login and invalidates its result.
// Cancelling the attempt's context is what releases the loopback port the
// sign-in holds, so the next attempt can bind it at once. It returns the
// advanced generation, which a fresh attempt stamps on its own result.
func (m *Model) stopOAuth() uint64 {
	if m.oauthCancel != nil {
		m.oauthCancel()
		m.oauthCancel = nil
	}
	m.oauthGen++
	return m.oauthGen
}

func (m *Model) cancel() tea.Cmd {
	// Invalidate any in-flight setup probe: an abandoned wizard must not act
	// on its result, success or failure alike.
	m.probeGen++
	// Drop the browser login too: an abandoned wizard must not keep a
	// loopback port open for the rest of the sign-in's timeout.
	m.stopOAuth()
	m.step = stepCancelled
	return func() tea.Msg { return CancelledMsg{} }
}

func (m *Model) back() tea.Cmd {
	// Leaving the login step any way at all abandons the attempt: the token
	// it may still produce must not land on a wizard that moved on.
	m.stopOAuth()
	switch m.step {
	case stepAPIKey:
		m.enterPickTemplate()
	case stepBaseURL:
		m.enterPickTemplate()
	case stepRename:
		switch m.renameReturnStep {
		case stepBaseURL:
			enterBaseURLStep(m)
		case stepRemoteGate:
			m.enterRemoteGate()
		default:
			m.enterSummary()
		}
	default:
		return m.cancel()
	}
	return nil
}

func (m *Model) enterPickTemplate() {
	m.step = stepPickTemplate
	m.title = "Connect a provider"
	m.subtitle = ""
	m.footer = "[↑↓] move [↵] pick [Esc] cancel"
	m.err = ""
	all := m.templates
	items := make([]picker.Item, 0, len(all)+1)
	items = append(items, picker.Item{
		Label:  "New custom provider…",
		Detail: "OpenAI-compatible endpoint",
		Value:  "openai_compatible",
		Pinned: true,
	})
	for _, tpl := range all {
		// The "New custom provider…" row above replaces the catalog's
		// openai_compatible entry; keep both out of the scrollable list.
		if tpl.ID == "openai_compatible" {
			continue
		}
		items = append(items, picker.Item{
			Label:  tpl.Label,
			Detail: tpl.BaseURL,
			Badge:  badgeForTemplate(tpl),
			Value:  tpl.ID,
		})
	}
	p := picker.New(m.title, "pick a template", items)
	p.SetAllowCustom(true)
	m.picker = p
}

func (m *Model) enterAPIKey() {
	m.step = stepAPIKey
	m.title = "API key"
	m.subtitle = m.template.KeyHint
	m.footer = "[↵] save  [Esc] back"
	m.err = ""
	ti := textfield.New()
	ti.EchoMode = textinput.EchoPassword
	ti.SetVirtualCursor(true)
	ti.Focus()
	if m.template.KeyEnv != "" {
		ti.Placeholder = "$" + m.template.KeyEnv + " · blank uses it · or paste a key"
	} else {
		ti.Placeholder = "$ENV_NAME to read from an env var, or paste a key"
	}
	m.input = ti
	m.picker = nil
}

func (m *Model) remoteBlocked(baseURL string) bool {
	return !probe.IsLocalhost(baseURL) &&
		!m.cfg.Privacy.RemoteProvidersAllowed &&
		!m.remoteEnabled
}

func (m *Model) enterRemoteGate() {
	m.step = stepRemoteGate
	m.title = "Remote providers are disabled"
	m.subtitle = "this endpoint is not on localhost (privacy.remote_providers)"
	m.footer = "[y] enable remote providers and continue  [Esc] back"
	m.err = ""
	m.picker = nil
}

// afterModelChosen completes the flow. The /models surface treats picking a
// model as the whole interaction and finishes at once; /connect still shows
// the review summary so the provider entry can be confirmed or renamed.
func (m *Model) afterModelChosen() (*Model, tea.Cmd) {
	if m.skipToIntroModel {
		m.step = stepDone
		m.title = "Connecting"
		m.footer = ""
		m.picker = nil
		return m, m.done()
	}
	m.enterSummary()
	return m, nil
}

func (m *Model) enterSummary() {
	m.step = stepSummary
	m.title = "Review provider"
	m.subtitle = ""
	m.footer = "[↵] confirm  [n] rename provider  [Esc] back"
	m.err = ""
	m.picker = nil
}

func (m *Model) enterRename(returnTo step) {
	m.step = stepRename
	m.renameReturnStep = returnTo
	m.title = "Rename provider"
	m.subtitle = "enter a new name for this provider"
	m.footer = "[↵] save  [Esc] back"
	m.err = ""
	ri := textfield.New()
	ri.SetVirtualCursor(true)
	ri.Focus()
	ri.SetValue(m.providerName)
	m.renameInput = ri
	m.picker = nil
}

func (m *Model) isCustomTemplate() bool {
	return m.template.ID == "custom" || m.template.ID == "openai_compatible"
}

func (m *Model) keySourceLabel() string {
	if m.providerCfg.APIKey != "" {
		return "key stored in config"
	}
	if m.providerCfg.APIKeyEnv != "" {
		return "$" + m.providerCfg.APIKeyEnv + " (env)"
	}
	return "none"
}

func (m *Model) renderSummary(pw int) string {
	var b strings.Builder
	b.WriteString(mutedStyle().Render("provider: ") + titleStyle().Render(m.providerName) + "\n")
	b.WriteString(mutedStyle().Render("endpoint: ") + titleStyle().Render(strutil.Truncate(m.providerCfg.BaseURL, pw-12, true)) + "\n")
	b.WriteString(mutedStyle().Render("key:      ") + titleStyle().Render(m.keySourceLabel()) + "\n")
	b.WriteString(mutedStyle().Render("model:    ") + titleStyle().Render(m.modelChosen) + "\n")
	if m.cfgPath != "" {
		b.WriteString(mutedStyle().Render("save to:  ") + titleStyle().Render(strutil.Truncate(m.cfgPath, pw-12, true)) + "\n")
	}
	return b.String()
}

func enterBaseURLStep(m *Model) {
	m.step = stepBaseURL
	m.title = "Base URL"
	m.subtitle = "OpenAI-compatible endpoint, e.g. https://host/v1"
	m.footer = "[↵] next  [Esc] back"
	m.err = ""
	ti := textfield.New()
	ti.SetVirtualCursor(true)
	ti.Focus()
	ti.Placeholder = "https://…/v1"
	m.input = ti
	m.picker = nil
}

func enterPickModelStep(m *Model, providerName string) {
	m.step = stepPickModel
	m.title = "Select model"
	if m.allProviders {
		m.subtitle = "all configured providers"
	} else {
		m.subtitle = providerName
	}
	m.footer = "[↑↓] move [↵] pick [^r] refresh [Esc] done"
	m.err = ""
	m.providerName = providerName
	if pc, ok := m.cfg.Providers[providerName]; ok {
		m.providerCfg = pc
	}
	m.picker = buildModelPicker(m, providerName)
}

func buildModelPicker(m *Model, providerName string) *picker.Model {
	var items []picker.Item
	if m.allProviders {
		// Collect models from every configured provider, sorted for stable order.
		pnames := make([]string, 0, len(m.cfg.Providers))
		for k := range m.cfg.Providers {
			pnames = append(pnames, k)
		}
		sort.Strings(pnames)
		for _, pn := range pnames {
			candidates := m.discovered[pn]
			if len(candidates) == 0 {
				if tpl, ok := m.providerTemplate(pn); ok {
					candidates = templateModelsToInfo(tpl.Models)
				}
			}
			if len(candidates) == 0 {
				// Keep the provider visible even with nothing discovered, or
				// it silently vanishes from the list. The note explains why.
				items = append(items, picker.Item{
					Label: "Enter model id manually", Detail: pn,
					Badge: m.emptyProviderNote(pn), Group: pn,
					Value: encodeModelValue(pn, "__manual__"),
				})
				continue
			}
			for _, mi := range candidates {
				badge := "◉ discovered"
				switch {
				case mi.Fallback:
					// The provider's built-in list is a guess about what its
					// endpoint serves: the live fetch failed, or nothing has
					// been discovered yet. Badging it "◉ discovered" is what
					// lets a stale hardcoded list pass for the current
					// catalog.
					badge = "◯ static default"
				case len(m.discovered[pn]) == 0:
					badge = "◯ catalog"
				}
				items = append(items, picker.Item{
					Label: mi.ID, Detail: pn, Badge: badge, Group: pn,
					Value: encodeModelValue(pn, mi.ID),
				})
			}
		}
	} else {
		candidates := m.models
		if len(candidates) == 0 {
			if cached, ok := m.discovered[providerName]; ok {
				candidates = cached
			}
		}
		if len(candidates) == 0 {
			if tpl, ok := m.providerTemplate(providerName); ok {
				candidates = templateModelsToInfo(tpl.Models)
			}
		}
		if len(candidates) == 0 {
			candidates = templateModelsToInfo(m.template.Models)
		}
		for _, mi := range candidates {
			badge := "◉ discovered"
			switch {
			case mi.Fallback:
				badge = "◯ static default"
			case len(m.models) == 0:
				badge = "◯ catalog"
			}
			items = append(items, picker.Item{Label: mi.ID, Detail: providerName, Badge: badge, Group: providerName, Value: mi.ID})
		}
	}
	if len(items) == 0 {
		items = append(items, picker.Item{Label: "Enter model id manually", Value: "__manual__", Badge: "custom"})
	}
	sub := "pick a model for " + providerName
	if m.allProviders {
		sub = "pick a model"
	}
	p := picker.New(m.title, sub, items)
	p.SetAllowCustom(true)
	return p
}

// emptyProviderNote explains why a configured provider has no model rows in
// all-providers mode: its probe failed, the privacy gate skipped it, or it
// simply returned nothing.
func (m *Model) emptyProviderNote(providerName string) string {
	if _, failed := m.probeErrs[providerName]; failed {
		return "◯ probe failed — ^r retries"
	}
	if pc, ok := m.cfg.Providers[providerName]; ok &&
		!probe.IsLocalhost(pc.BaseURL) &&
		!m.cfg.Privacy.RemoteProvidersAllowed {
		return "◯ remote discovery disabled (privacy.remote_providers)"
	}
	return "◯ no models discovered"
}

// templateModelsToInfo wraps a template's catalog model IDs in ModelInfo
// records so the picker can treat catalog and discovered models uniformly.
// Templates have no per-model limits, so all fields except ID and Fallback are
// zero. Fallback is set: a template's list is the provider's built-in static
// list, not something its endpoint reported, and the picker badges it as such
// instead of passing it off as discovered.
func templateModelsToInfo(ids []string) []schema.ModelInfo {
	out := make([]schema.ModelInfo, len(ids))
	for i, id := range ids {
		out[i] = schema.ModelInfo{ID: id, Fallback: true}
	}
	return out
}

func badgeForTemplate(tpl acpwire.ProviderTemplate) string {
	if tpl.Local {
		return "local"
	}
	return "remote"
}

func (m *Model) handlePickerPicked(value string) (*Model, tea.Cmd) {
	if m.step == stepPickModel {
		// When AllProviders is set, the value is encoded with provider prefix.
		p, mdl := decodeModelValue(value)
		if mdl == "__manual__" {
			// Scope a typed-in model id to this row's provider, then let the
			// user enter the id via the picker's custom-value path.
			if p != "" {
				m.providerName = p
				if pc, ok := m.cfg.Providers[p]; ok {
					m.providerCfg = pc
				}
			}
			return m, nil
		}
		if p != "" {
			m.providerName = p
			if pc, ok := m.cfg.Providers[p]; ok {
				m.providerCfg = pc
			}
			m.modelChosen = mdl
		} else {
			m.modelChosen = value
		}
		// Both flows prepare presets before completing: /models skipped the
		// summary, but it must not skip this.
		return m.afterModelChosen()
	}
	tpl, ok := m.lookupTemplate(value)
	if !ok {
		if value == "custom" || strings.HasPrefix(value, "@ai-sdk/") {
			m.template = acpwire.ProviderTemplate{ID: "custom", Type: "openai_compatible"}
			m.providerCfg = config.ProviderConfig{Type: "openai_compatible", Template: "custom"}
			enterBaseURLStep(m)
			return m, nil
		}
		m.template = acpwire.ProviderTemplate{ID: value, Type: "openai_compatible"}
		m.providerCfg = config.ProviderConfig{Type: "openai_compatible", Template: value}
		enterBaseURLStep(m)
		return m, nil
	}
	m.template = tpl
	m.providerCfg = config.ProviderConfig{Type: tpl.Type, BaseURL: tpl.BaseURL, APIKeyEnv: tpl.KeyEnv, Auth: tpl.Auth, ToolCalling: tpl.ToolCalling, StructuredOutput: tpl.StructuredOutput, TemperatureLocked: tpl.TemperatureLocked, Template: tpl.ID}
	if tpl.BaseURL == "" {
		enterBaseURLStep(m)
		return m, nil
	}
	if tpl.Local {
		return m.enterProbing()
	}
	if m.remoteBlocked(tpl.BaseURL) {
		m.enterRemoteGate()
		return m, nil
	}
	// An OAuth template has no API key: walk the browser login instead.
	if tpl.Auth == "oauth" {
		return m.enterOAuthLogin()
	}
	m.enterAPIKey()
	return m, nil
}

// enterOAuthLogin starts the browser login for an OAuth template.
//
// The provider name must be settled before the flow starts, because the
// token is stored under marshal:provider:<name> — a rename afterwards would
// orphan the token.
func (m *Model) enterOAuthLogin() (*Model, tea.Cmd) {
	if m.providerName == "" {
		m.providerName = m.uniqueName()
	}
	m.step = stepOAuthLogin
	m.title = "Sign in"
	m.subtitle = m.template.Label
	m.footer = "[Esc] cancel"
	m.err = ""
	m.picker = nil
	// A new attempt starts at the top of the link: a page left over from an
	// earlier attempt's URL would hide the link that replaced it.
	m.oauthPage = oauthurl.Body{}

	// The catalog is the host's, so a wizard built without one never reaches
	// an OAuth template. Defend the invariant anyway: the rest of this panel
	// fails its probes rather than dereferencing a nil host.
	if m.host == nil {
		m.err = "sign-in needs the agent side: no client host"
		return m, nil
	}
	// A session with no display cannot open a browser for the loopback
	// callback, so it signs in with a code from the start.
	return m.startOAuth(!hasOAuthDisplay())
}

// startOAuth replaces any previous attempt with a new one: the browser
// loopback unless code is set, in which case the device-code sign-in.
func (m *Model) startOAuth(code bool) (*Model, tea.Cmd) {
	m.oauthCode = code
	m.oauthDisplay = &oauthDisplay{}
	m.oauthPage = oauthurl.Body{}
	m.err = ""
	m.footer = "[Esc] cancel"
	// A fresh attempt supersedes any abandoned one: stopOAuth releases the
	// previous login's loopback port and advances the generation so its late
	// result cannot advance this attempt.
	gen := m.stopOAuth()
	timeout := oauthLoginTimeout
	if code {
		timeout = oauthCodeLoginTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	m.oauthCancel = cancel
	if code {
		return m, oauthLoginCode(ctx, m.host, m.providerName, gen, m.oauthDisplay)
	}
	return m, oauthLogin(ctx, m.host, m.providerName, gen, m.oauthDisplay, m.openBrowser)
}

// oauthURL returns the authorization URL the running flow has produced, or
// "" when it has not been shown yet.
func (m *Model) oauthURL() string {
	return m.oauthPrompt().URL
}

// oauthPrompt returns what the running flow has shown, or a zero prompt.
func (m *Model) oauthPrompt() acpclient.LoginPrompt {
	if m.oauthDisplay == nil {
		return acpclient.LoginPrompt{}
	}
	return m.oauthDisplay.Prompt()
}

// handleOAuthDone advances to model selection on success, or shows the
// failure and stays put so the user can retry or cancel. A result from a
// superseded attempt is dropped: only the attempt the wizard is waiting on
// may move it.
func (m *Model) handleOAuthDone(msg OAuthDoneMsg) (*Model, tea.Cmd) {
	if msg.Gen != m.oauthGen || msg.Provider != m.providerName || m.step != stepOAuthLogin {
		return m, nil // stale result from an abandoned flow
	}
	// The attempt is over either way: release its context, and advance the
	// generation so a duplicate delivery of the same result is stale too.
	m.stopOAuth()
	if msg.Err != nil {
		// No loopback port was free, so the browser way cannot start here.
		// A code sign-in needs none, and starts by itself.
		if !m.oauthCode && noLoopbackPort(msg.Err) {
			return m.startOAuth(true)
		}
		m.err = "sign-in failed: " + msg.Err.Error()
		m.footer = "[Esc] cancel"
		return m, nil
	}
	return m.enterProbing()
}

// noLoopbackPort reports whether err is the engine's refusal to bind a
// registered loopback port.
func noLoopbackPort(err error) bool {
	return strings.Contains(strings.ToLower(err.Error()), "no registered loopback port")
}

// WizardProbeResult carries a setup probe's completion together with the
// wizard instance and the attempt that dispatched it. Only the owner of the
// current attempt may act on it: the result of a skipped, superseded,
// cancelled or replaced wizard is stale even when it succeeded.
type WizardProbeResult struct {
	Owner      *Model
	Generation uint64
	Result     probe.ResultMsg
}

// AcceptsWizardProbe reports whether msg is the completion of this wizard's
// current setup probe. It is a pure predicate: it changes no state, so a
// caller can ask before deciding whether to touch the shared model cache.
func (m *Model) AcceptsWizardProbe(msg WizardProbeResult) bool {
	if msg.Owner != m || msg.Generation != m.probeGen {
		return false
	}
	if m.step != stepProbing {
		return false
	}
	name := msg.Result.Provider
	if name == "" {
		name = m.providerName
	}
	return name == m.providerName
}

func (m *Model) handleProbeResult(msg probe.ResultMsg) (*Model, tea.Cmd) {
	if msg.FieldID == parentModelProbeFieldID && (!m.allProviders || m.step != stepPickModel) {
		// /models discovery runs in the parent model. It may refresh this
		// picker only while the picker is the all-provider model-selection
		// step; anywhere else it is not this wizard's result, and treating it
		// as a setup probe would advance or fail a step it knows nothing
		// about.
		return m, nil
	}
	name := msg.Provider
	if name == "" {
		name = m.providerName
	}
	if msg.Err != nil {
		if m.allProviders {
			// One provider's failure must not disturb the others; note it on
			// that provider's picker rows instead of the (invisible) probing
			// step's inline error.
			if m.probeErrs == nil {
				m.probeErrs = map[string]error{}
			}
			m.probeErrs[name] = msg.Err
			m.rebuildModelPicker()
			return m, nil
		}
		m.err = "✗ " + strutil.Truncate(msg.Err.Error(), 72, true)
		if hint := probeHint(msg.Err); hint != "" {
			m.err += "\n  ↳ " + hint
		}
		m.footer = "[r] retry  [s] skip  [Esc] cancel"
		return m, nil
	}
	delete(m.probeErrs, name)
	if m.discovered != nil {
		m.discovered[name] = msg.Models
	}
	if m.allProviders {
		// Results arrive interleaved across providers; the scoped m.models
		// belongs to the single-provider flow only. Rebuild rows in place so
		// the user's filter and position survive each delivery.
		m.rebuildModelPicker()
		return m, nil
	}
	m.models = msg.Models
	_, advCmd := m.advanceToPickModel()
	return m, advCmd
}

// rebuildModelPicker refreshes the model rows (e.g. after a probe result)
// without replacing the picker: the user's filter text and selected model both
// live on that instance. ReplaceItems re-binds the selection by value, so a
// row that arrives under a different provider cannot capture a choice the user
// already made, and it reports when the chosen row disappeared.
func (m *Model) rebuildModelPicker() {
	fresh := buildModelPicker(m, m.providerName)
	if m.picker == nil {
		m.picker = fresh
		return
	}
	m.picker.ReplaceItems(fresh.Items())
}

// probeHint maps common connection failures to a one-line remediation.
func probeHint(err error) string {
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "connection refused"):
		return "is the server running at this URL?"
	case strings.Contains(msg, "no such host"):
		return "hostname not found — check the base URL"
	case strings.Contains(msg, "401") || strings.Contains(msg, "unauthorized"):
		return "key rejected — check the API key or env var"
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline exceeded"):
		return "timed out — server unreachable or slow"
	case strings.Contains(msg, "certificate"):
		return "TLS problem — check https vs http in the base URL"
	}
	return ""
}

func (m *Model) handleKey(k tea.KeyPressMsg) (*Model, tea.Cmd) {
	ks := k.String()
	switch m.step {
	case stepOAuthLogin:
		if ks == "c" {
			if m.oauthCode {
				return m, nil
			}
			return m.startOAuth(true)
		}
		if ks == "enter" {
			if u := m.oauthURL(); u != "" {
				return m, func() tea.Msg { return CopyLinkMsg{URL: u} }
			}
			return m, nil
		}
		if ks == "esc" {
			return m, m.cancel()
		}
		// PgUp/PgDn/Home/End page the wrapped sign-in link, so the whole
		// URL can be read and selected in the terminal when no clipboard
		// carries it (an SSH session whose terminal ignores OSC 52).
		m.oauthPage.Move(ks)
		return m, nil
	case stepBaseURL, stepAPIKey:
		switch ks {
		case "esc":
			return m, m.back()
		case "enter":
			return m.confirmInput()
		default:
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(k)
			return m, cmd
		}
	case stepPickTemplate, stepPickModel:
		if ks == "esc" {
			return m, m.cancel()
		}
		// ctrl+r is intercepted here (not by the picker) so a bare "r"
		// still falls through to the filter input — every printable key
		// the picker doesn't recognise edits the filter box.
		if m.step == stepPickModel && ks == "ctrl+r" {
			return m, m.refreshCmd()
		}
		if m.picker == nil {
			return m, nil
		}
		cmd := m.picker.Update(k)
		return m, cmd
	case stepProbing:
		if ks == "esc" {
			return m, m.cancel()
		}
		if ks == "r" {
			return m.enterProbing()
		}
		if ks == "s" {
			return m.skipProbe()
		}
		return m, nil
	case stepRemoteGate:
		switch ks {
		case "y":
			m.remoteEnabled = true
			if m.isCustomTemplate() {
				m.providerName = m.uniqueName()
				m.enterRename(stepRemoteGate)
				return m, nil
			}
			// An OAuth template has no API key: enabling remote providers
			// must route to the login, not to a key prompt the provider
			// would ignore. Without this branch the wizard would complete
			// unauthenticated and only fail on the first chat.
			if m.template.Auth == "oauth" {
				return m.enterOAuthLogin()
			}
			m.enterAPIKey()
			return m, nil
		case "esc":
			m.enterPickTemplate()
			return m, nil
		}
		return m, nil
	case stepSummary:
		switch ks {
		case "enter":
			m.step = stepDone
			return m, m.done()
		case "n":
			m.enterRename(stepSummary)
			return m, nil
		case "esc":
			enterPickModelStep(m, m.providerName)
			return m, nil
		}
		return m, nil
	case stepRename:
		switch ks {
		case "enter":
			return m.confirmRename()
		case "esc":
			return m, m.back()
		default:
			var cmd tea.Cmd
			m.renameInput, cmd = m.renameInput.Update(k)
			return m, cmd
		}
	}
	if ks == "esc" {
		return m, m.cancel()
	}
	return m, nil
}

func (m *Model) confirmInput() (*Model, tea.Cmd) {
	v := strings.TrimSpace(m.input.Value())
	switch m.step {
	case stepBaseURL:
		if v == "" {
			m.err = "base URL cannot be empty"
			return m, nil
		}
		m.providerCfg.BaseURL = v
		if m.remoteBlocked(v) {
			m.enterRemoteGate()
			return m, nil
		}
		if m.isCustomTemplate() {
			m.providerName = m.uniqueName()
			m.enterRename(stepBaseURL)
			return m, nil
		}
		m.enterAPIKey()
		return m, nil
	case stepAPIKey:
		if strings.HasPrefix(v, "$") {
			name := strings.TrimPrefix(v, "$")
			if name == "" {
				m.err = "env var name cannot be empty"
				return m, nil
			}
			m.providerCfg.APIKeyEnv = name
			m.providerCfg.APIKey = ""
		} else if v != "" {
			m.providerCfg.APIKey = v
			m.providerCfg.APIKeyEnv = "" // clear template env reference when using a literal key
		} else if m.template.KeyEnv != "" {
			m.providerCfg.APIKeyEnv = m.template.KeyEnv
			m.providerCfg.APIKey = ""
		}
		return m.enterProbing()
	}
	return m, nil
}

func (m *Model) confirmRename() (*Model, tea.Cmd) {
	v := strings.TrimSpace(m.renameInput.Value())
	if v == "" {
		m.err = "name cannot be empty"
		return m, nil
	}
	if _, exists := m.cfg.Providers[v]; exists && v != m.providerName {
		m.err = "a provider with that name already exists"
		return m, nil
	}
	m.providerName = v
	switch m.renameReturnStep {
	case stepBaseURL, stepRemoteGate:
		m.enterAPIKey()
		return m, nil
	default:
		m.enterSummary()
		return m, nil
	}
}

func (m *Model) enterProbing() (*Model, tea.Cmd) {
	m.step = stepProbing
	m.title = "Connecting"
	m.subtitle = m.template.Label
	m.footer = "[r] retry  [s] skip  [Esc] cancel"
	m.err = ""
	m.picker = nil
	if m.providerName == "" {
		m.providerName = m.uniqueName()
	}
	if m.providerCfg.Template == "" && m.template.ID != "" {
		m.providerCfg.Template = m.template.ID
	}
	m.providerCfg.Type = orDefault(m.template.Type, "openai_compatible")
	m.probeStart = time.Now().UnixNano()
	m.spinner = 0
	// A new attempt: any result still in flight is now stale.
	m.probeGen++
	return m, tea.Batch(m.runProbe(), tick())
}

func (m *Model) skipProbe() (*Model, tea.Cmd) {
	// Skipping abandons the probe; its result must not land later.
	m.probeGen++
	m.models = templateModelsToInfo(m.template.Models)
	return m.advanceToPickModel()
}

func (m *Model) advanceToPickModel() (*Model, tea.Cmd) {
	enterPickModelStep(m, m.providerName)
	return m, nil
}

// parentModelProbeFieldID is the FieldID on a model discovery probe launched
// by the /models flow in the parent model. This wizard's own setup probe uses
// "connect" (see runProbe), so a result carrying this field id is never the
// wizard's own probe.
const parentModelProbeFieldID = "models"

// runProbe dispatches this wizard's setup probe and tags its completion with
// the wizard instance and attempt, so only the current attempt can act on it.
func (m *Model) runProbe() tea.Cmd {
	owner := m
	gen := m.probeGen
	inner := probe.Provider(m.host, "connect", m.providerName, m.providerCfg)
	return func() tea.Msg {
		res, ok := inner().(probe.ResultMsg)
		if !ok {
			return nil
		}
		return WizardProbeResult{Owner: owner, Generation: gen, Result: res}
	}
}

// refreshCmd emits a RefreshMsg naming the providers whose entries the
// picker is currently showing, so the parent TUI can evict and re-probe
// them. In single-provider mode only the scoped provider is listed; in
// all-providers mode every provider with a populated discovered map (or
// the active providerName) is included.
func (m *Model) refreshCmd() tea.Cmd {
	names := map[string]struct{}{m.providerName: {}}
	if m.allProviders {
		for pn := range m.discovered {
			if len(m.discovered[pn]) > 0 {
				names[pn] = struct{}{}
			}
		}
		// A refresh is the picker's only way to retry a provider whose probe
		// failed, and a failed provider has no catalog models to be found by
		// the loop above. Ask for those too, plus every configured provider
		// the picker has no models for yet.
		for pn := range m.probeErrs {
			names[pn] = struct{}{}
		}
		for pn := range m.cfg.Providers {
			if len(m.discovered[pn]) == 0 {
				names[pn] = struct{}{}
			}
			if tpl, ok := m.providerTemplate(pn); ok && len(tpl.Models) > 0 {
				names[pn] = struct{}{}
			}
		}
	}
	providers := make([]string, 0, len(names))
	for n := range names {
		providers = append(providers, n)
	}
	sort.Strings(providers)
	return func() tea.Msg { return RefreshMsg{Providers: providers} }
}

func (m *Model) done() tea.Cmd {
	return func() tea.Msg {
		return DoneMsg{
			Provider:      m.providerName,
			Model:         m.modelChosen,
			ProviderCfg:   m.providerCfg,
			EnabledRemote: m.remoteEnabled,
		}
	}
}

func (m *Model) uniqueName() string {
	base := nameBase(m.template.ID, m.providerCfg.BaseURL)
	existing := map[string]bool{}
	for k := range m.cfg.Providers {
		existing[k] = true
	}
	return strutil.UniqueName(base, existing)
}

// nameBase picks the default provider name base. For known templates it uses
// the template ID; for custom/openai-compatible entries it tries to derive a
// readable name from the base URL host.
func nameBase(templateID, baseURL string) string {
	if templateID != "" && templateID != "custom" && templateID != "openai_compatible" {
		return templateID
	}
	if host := hostBase(baseURL); host != "" {
		return host
	}
	return "custom"
}

// hostBase extracts a clean host from a URL: scheme and path are removed,
// the port is stripped, and leading "api."/"www." prefixes are removed.
// u.Hostname() is used (rather than manual port splitting) so IPv6 literals
// like "[::1]:11434" resolve to "::1" instead of a malformed "[".
func hostBase(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" {
		return ""
	}
	host := u.Hostname()
	host = strings.TrimPrefix(host, "api.")
	host = strings.TrimPrefix(host, "www.")
	return host
}

// providerTemplate looks up the catalog template for a configured provider.
// It prefers the stored template ID so renamed providers still resolve to
// their original catalog models.
func (m *Model) providerTemplate(pn string) (acpwire.ProviderTemplate, bool) {
	pc, ok := m.cfg.Providers[pn]
	if !ok {
		return acpwire.ProviderTemplate{}, false
	}
	id := pn
	if pc.Template != "" {
		id = pc.Template
	}
	return m.lookupTemplate(id)
}

// lookupTemplate finds a catalog template by ID in the list the host served at
// construction. A nil host served none, so nothing matches.
func (m *Model) lookupTemplate(id string) (acpwire.ProviderTemplate, bool) {
	for _, tpl := range m.templates {
		if tpl.ID == id {
			return tpl, true
		}
	}
	return acpwire.ProviderTemplate{}, false
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
