package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/customreport"
	"github.com/whippet/whippet/services/server/internal/interactive"
	"github.com/whippet/whippet/services/server/internal/node"
	"github.com/whippet/whippet/services/server/internal/notice"
	"github.com/whippet/whippet/services/server/internal/run"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type managerAuthorization interface {
	Authorize(context.Context, string, bool) (node.Principal, error)
	TargetAllowed(context.Context, string, string, node.Principal) bool
}

type runAPI interface {
	CreateRunWithOptions(context.Context, string, run.RunOptions) (run.Run, error)
	Runs(context.Context, string) ([]run.Run, error)
	RunSummaries(context.Context, string, run.SummaryQuery) (run.HistoryPage[run.Run], error)
	Run(context.Context, string) (run.Run, error)
	Cancel(context.Context, string) (run.Run, error)
	UploadAllowed(context.Context, string, string, string) error
	SaveArtifact(context.Context, run.Artifact) error
	Artifact(context.Context, string, string) (run.Artifact, error)
	ListArtifacts(context.Context, string) ([]run.ArtifactInfo, error)
}

type HealthConfig struct {
	Workspace, Manager string
	Probes             map[string]HealthProbe
}

type API struct {
	Interactive       http.Handler
	Reviews           *interactive.Reviews
	progress          progressHub
	Health            HealthConfig
	services          Dependencies
	artifacts         run.ArtifactStorage
	engine            transport
	token             string
	adminToken        string
	publicOrigin      string
	adminSessions     *access.Sessions
	inspections       *run.InspectionConfig
	log               *slog.Logger
	liveViewer        http.Handler
	liveMedia         http.Handler
	agentAdmin        *agentAdminState
	agentBridge       AgentBridge
	agentExecution    AgentExecution
	delegatedEvidence DelegatedEvidence
	agentCredentials  AgentCredentials
	corgiAdmin        CorgiAdmin
	sessionViewer     http.Handler
	sessionMedia      http.Handler
}

func New(deps Dependencies, artifacts run.ArtifactStorage, engine transport, token string, log *slog.Logger) *API {
	if deps.Sessions == nil {
		deps.Sessions = access.NewSessions()
	}
	return &API{
		services: deps, artifacts: artifacts, engine: engine, token: token, log: log,
		adminSessions: deps.Sessions,
	}
}

// WithAdminAccess configures the shared development key and public browser origin.
func (a *API) WithAdminAccess(token, publicOrigin string) *API {
	a.adminToken, a.publicOrigin = token, publicOrigin
	return a
}

// Configure once before serving; long-lived live sockets have their own lease.
func (a *API) WithLiveHandlers(viewer, media http.Handler) *API {
	a.liveViewer, a.liveMedia = viewer, media
	return a
}

func (a *API) WithSessionLiveHandlers(viewer, media http.Handler) *API {
	a.sessionViewer, a.sessionMedia = viewer, media
	return a
}

func (a *API) WithInspectionConfig(config *run.InspectionConfig) *API {
	a.inspections = config
	return a
}

func (a *API) Handler(managerConnect http.Handler) http.Handler {
	mux := http.NewServeMux()
	a.RegisterAdminHealth(mux, a.Health.Workspace, a.Health.Manager, a.Health.Probes)
	handle := func(pattern string, next http.HandlerFunc) { mux.Handle(pattern, boundedRequest(next)) }
	site := func(pattern string, permission siteAccess, next http.HandlerFunc) {
		handle(pattern, a.siteAPI(permission, next))
	}
	workspace := func(pattern string, permission core.WorkspaceAccess, next http.HandlerFunc) {
		handle(pattern, a.workspaceAPI(workspaceByID, permission, next))
	}
	test := func(pattern string, next http.HandlerFunc) {
		handle(pattern, a.workspaceAPI(workspaceByTest, core.UseTests, next))
	}
	plan := func(pattern string, next http.HandlerFunc) {
		handle(pattern, a.workspaceAPI(workspaceByPlan, core.UseTests, next))
	}
	run := func(pattern string, next http.HandlerFunc) {
		handle(pattern, a.workspaceAPI(workspaceByRun, core.UseTests, next))
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
	handle("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := a.services.Ready(r.Context()); err != nil {
			writeError(w, 503, "not_ready", "database unavailable")
			return
		}
		writeJSON(w, 200, map[string]string{"status": "ready"})
	})
	mux.Handle("/mcp", boundedRequest(a.mcpHandler()))
	if a.Interactive != nil {
		mux.Handle("/mcp/interactive/v1", boundedRequest(a.Interactive))
	}
	a.registerManagementRoutes(mux)
	a.registerAgentAdminRoutes(mux)
	a.registerCorgiRoutes(mux)
	a.registerAgentBridgeRoutes(mux)
	a.registerAgentExecutionRoutes(mux)
	a.registerDelegatedEvidenceRoutes(mux)
	a.registerAgentCredentialRoutes(mux)
	if a.inspections != nil {
		handle("GET /api/inspections/workspaces/{workspaceId}/runs", a.inspectionHTTP)
		handle("POST /api/inspections/workspaces/{workspaceId}/runs", a.inspectionHTTP)
		handle("GET /api/inspections/workspaces/{workspaceId}/runs/{runId}", a.inspectionHTTP)
		handle("POST /api/inspections/workspaces/{workspaceId}/runs/{runId}/links", a.inspectionHTTP)
		handle("POST /api/retests/workspaces/{workspaceId}/runs", a.retestHTTP)
		handle("GET /api/retests/workspaces/{workspaceId}/runs/{runId}", a.retestHTTP)
	}
	handle("POST /api/dev-login", a.devLogin)
	handle("POST /api/dev-logout", a.devLogout)
	site("GET /api/me", signedIn, a.me)
	site("GET /api/users", manageDirectory, a.users)
	site("PATCH /api/users/{userId}/role", manageSiteRoles, a.updateUserRole)
	site("GET /api/admin/workspaces", manageSiteWorkspaces, a.listManagedWorkspaces)
	site("GET /api/admin/workspaces/{id}", manageSiteWorkspaces, a.managedWorkspace)
	site("PATCH /api/admin/workspaces/{id}", manageSiteWorkspaces, a.renameWorkspaceHTTP)
	site("POST /api/admin/workspaces/{id}/archive", manageSiteWorkspaces, a.archiveWorkspaceHTTP)
	site("POST /api/admin/workspaces/{id}/restore", manageSiteWorkspaces, a.restoreWorkspaceHTTP)
	site("GET /api/workspaces", signedIn, a.workspaces)
	site("POST /api/workspaces", createWorkspaces, a.createWorkspace)
	workspace("POST /api/workspaces/{id}/agent-tokens", core.ManageAgentTokens, a.mcpFeature(a.createAgentToken))
	workspace("GET /api/workspaces/{id}/agent-tokens", core.ManageAgentTokens, a.mcpFeature(a.listAgentTokens))
	workspace("DELETE /api/workspaces/{id}/agent-tokens/{tokenId}", core.ManageAgentTokens, a.mcpFeature(a.revokeAgentToken))
	workspace("GET /api/workspaces/{id}/agent-tool-audit", core.ManageAgentTokens, a.mcpFeature(a.listAgentAudit))
	handle("GET /api/workspaces/{id}/browser-sessions", a.mcpFeature(a.workspaceAPI(workspaceByID, core.ManageSettings, a.listBrowserSessions)))
	workspace("GET /api/workspaces/{id}/conversation", core.ManageSettings, a.workspaceConversation)
	workspace("GET /api/workspaces/{id}/message-requests/{key}", core.UseTests, a.messageStatus)
	workspace("GET /api/workspaces/{id}/message-requests/{key}/events", core.UseTests, a.progressEvent)
	workspace("POST /api/workspaces/{id}/message-requests/{key}/cancel", core.UseTests, a.messageStatus)
	workspace("POST /api/workspaces/{id}/messages", core.ManageSettings, a.workspaceMessage)
	workspace("GET /api/workspaces/{id}/proposals/{proposalId}", core.ManageSettings, a.workspaceProposal)
	workspace("POST /api/workspaces/{id}/proposals/{proposalId}/{action}", core.ManageSettings, a.workspaceProposalAction)
	workspace("POST /api/workspaces/{id}/proposals/{proposalId}/verify-login", core.ManageSettings, a.verifyWorkspaceLogin)
	workspace("PUT /api/workspaces/{id}/proposals/{proposalId}/test-accounts/{accountId}/credentials", core.ManageSettings, a.workspaceProposalCredentials)
	workspace("DELETE /api/workspaces/{id}/proposals/{proposalId}/test-accounts/{accountId}/credentials", core.ManageSettings, a.workspaceProposalCredentials)
	workspace("PATCH /api/workspaces/{id}/test-accounts/{accountId}", core.ManageSettings, a.patchWorkspaceTestAccount)
	workspace("PUT /api/workspaces/{id}/roles/{roleId}/credentials", core.ManageSettings, a.workspaceCredentials)
	workspace("DELETE /api/workspaces/{id}/roles/{roleId}/credentials", core.ManageSettings, a.workspaceCredentials)
	workspace("GET /api/workspaces/{id}", core.UseTests, a.workspace)
	workspace("PATCH /api/workspaces/{id}", core.ManageSettings, a.patchWorkspace)
	workspace("GET /api/workspaces/{id}/members", core.ManageMembers, a.workspaceMembers)
	workspace("PUT /api/workspaces/{id}/members/{userId}", core.ManageMembers, a.updateWorkspaceMember)
	if a.Reviews != nil {
		workspace("GET /api/workspaces/{id}/interactive-reviews", core.UseTests, a.interactiveReview)
		workspace("GET /api/workspaces/{id}/interactive-reviews/{reviewId}", core.UseTests, a.interactiveReview)
		workspace("POST /api/workspaces/{id}/interactive-reviews/{reviewId}", core.UseTests, a.interactiveReview)
		workspace("POST /api/workspaces/{id}/interactive-reviews/{reviewId}/execution", core.UseTests, a.interactiveExecution)
		workspace("GET /api/workspaces/{id}/interactive-approvals", core.UseTests, a.interactiveExecution)
		workspace("POST /api/workspaces/{id}/interactive-approvals", core.UseTests, a.interactiveExecution)
	}
	workspace("GET /api/workspaces/{id}/tests", core.UseTests, a.tests)
	workspace("GET /api/workspaces/{id}/run-activity", core.UseTests, a.runActivity)
	workspace("GET /api/workspaces/{id}/archived-tests", core.UseTests, a.archivedTests)
	workspace("POST /api/workspaces/{id}/tests", core.UseTests, a.createTest)
	test("GET /api/tests/{id}", a.test)
	test("POST /api/tests/{id}/archive", a.archiveTest)
	test("PATCH /api/tests/{id}/metadata", a.patchTestMetadata)
	test("POST /api/tests/{id}/editing-session", a.startEditing)
	test("GET /api/tests/{id}/editing-session", a.editingSession)
	test("GET /api/tests/{id}/editing-sessions/{sessionId}", a.editingSession)
	test("GET /api/tests/{id}/editing-sessions/{sessionId}/events", a.progressEvent)
	test("POST /api/tests/{id}/editing-sessions/{sessionId}/discard", a.discardEditing)
	test("POST /api/tests/{id}/editing-sessions/{sessionId}/replace-with-new-test", a.replaceDraftWithNewTest)
	test("POST /api/tests/{id}/editing-sessions/{sessionId}/similar-test", a.decideSimilarTest)
	test("POST /api/tests/{id}/draft/summary", a.createSummary)
	test("GET /api/tests/{id}/draft", a.draft)
	test("PUT /api/tests/{id}/draft", a.saveDraft)
	test("POST /api/tests/{id}/draft/validate", a.validateDraft)
	test("GET "+customReportRoute, a.customReportSessionHTTP("state"))
	test("PUT "+customReportRoute, a.customReportSessionHTTP("proposal"))
	test("POST "+customReportRoute+"/decision", a.customReportSessionHTTP("decision"))
	test("POST "+customReportRoute+"/previews", a.customReportSessionHTTP("preview"))
	test("GET "+customReportRoute+"/previews/{previewId}", a.customReportSessionHTTP("read_preview"))
	test("POST "+customReportRoute+"/adopt", a.customReportSessionHTTP("adopt"))
	test("POST /api/tests/{id}/publish", a.publish)
	test("GET /api/tests/{id}/versions", a.versions)
	test("GET /api/tests/{id}/versions/{versionId}", a.version)
	test("GET /api/tests/{id}/versions/{versionId}/conversation", a.versionConversation)
	test("GET /api/tests/{id}/conversation", a.conversation)
	workspace("GET /api/workspaces/{id}/catalog", core.UseTests, a.catalog)
	test("GET /api/tests/{id}/plan", a.getPlan)
	test("PUT /api/tests/{id}/plan", a.putPlan)
	plan("POST /api/plans/{id}/confirm", a.confirmPlan)
	plan("POST /api/plans/{id}/stages/{stageId}/split", a.splitPlanStage)
	plan("GET /api/plans/{id}/stages/{stageId}/retry", a.stageRetry)
	plan("POST /api/plans/{id}/stages/{stageId}/retry", a.stageRetry)
	plan("POST /api/plans/{id}/stages/{stageId}/continue", a.continuePlanStage)
	plan("POST /api/plans/{id}/cancel", a.cancelPlan)
	plan("POST /api/plans/{id}/publish", a.publishPlan)
	plan("POST /api/plans/{id}/summary", a.createPlanSummary)
	plan("GET /api/plans/{id}/summary", a.getPlanSummary)
	test("POST /api/tests/{id}/messages", a.createAuthor)
	test("POST /api/tests/{id}/runs", a.createRun)
	test("GET /api/tests/{id}/runs", a.runs)
	run("GET /api/runs/{id}", a.run)
	run("GET /api/runs/{id}/artifacts", a.listArtifacts)
	run("POST /api/runs/{id}/cancel", a.cancel)
	run("POST /api/runs/{id}/continue", a.continueAuthor)
	run("GET /api/runs/{id}/artifacts/{name...}", a.artifact)
	handle("GET /api/runs/{id}/report-view/{reportGrant}/{name...}", a.reportView)
	handle("POST /api/manager/runs/{id}/artifacts/{name...}", a.upload)
	mux.Handle("POST /api/manager/runs/{id}/attempts/{attemptId}/credentials/resolve", boundedRequest(a.ManagerAuth(http.HandlerFunc(a.resolveCredentials))))
	mux.Handle("POST /api/manager/browser-sessions/{sessionId}/leases/{leaseId}/credentials/resolve", boundedRequest(a.ManagerAuth(http.HandlerFunc(a.resolveBrowserSessionCredentials))))
	mux.Handle("POST /api/manager/runs/{id}/attempts/{attemptId}/tools", boundedRequest(a.ManagerAuth(http.HandlerFunc(a.harnessTool))))
	mux.Handle("POST /api/manager/runs/{id}/attempts/{attemptId}/agent-gateway/{operation}", boundedRequest(a.ManagerAuth(http.HandlerFunc(a.gatewayWorkerCall))))
	if managerConnect != nil {
		mux.Handle("GET /api/manager/connect", a.ManagerAuth(managerConnect))
	}
	if a.liveViewer != nil {
		mux.HandleFunc("GET /api/runs/{id}/live", a.liveWorkspaceAPI(workspaceByRun, core.UseTests, a.liveViewer))
	}
	if a.liveMedia != nil {
		mux.Handle("GET /api/manager/runs/{id}/live", a.ManagerAuth(a.liveMedia))
	}
	if a.sessionViewer != nil {
		mux.HandleFunc("GET /api/browser-sessions/{sessionId}/leases/{leaseId}/live", a.mcpFeature(a.liveWorkspaceAPI(workspaceByBrowserLease, core.ManageSettings, a.sessionViewer)))
	}
	if a.sessionMedia != nil {
		mux.Handle("GET /api/manager/browser-sessions/{sessionId}/leases/{leaseId}/live", a.ManagerAuth(a.sessionMedia))
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { writeError(w, 404, "not_found", "route not found") })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
}

func boundedRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *API) ManagerAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers := r.Header.Values("Authorization")
		var principal node.Principal
		valid := len(headers) == 1 && strings.HasPrefix(headers[0], "Bearer ") && len(headers[0]) > len("Bearer ")
		if valid {
			secret := strings.TrimPrefix(headers[0], "Bearer ")
			deploymentToken := a.token != "" && subtle.ConstantTimeCompare([]byte(secret), []byte(a.token)) == 1
			principal.DeploymentToken = deploymentToken
			if a.services.ManagerAuth != nil && (deploymentToken || r.TLS != nil) {
				var err error
				principal, err = a.services.ManagerAuth.Authorize(r.Context(), secret, deploymentToken)
				valid = err == nil
				if valid && !a.services.ManagerAuth.TargetAllowed(r.Context(), r.PathValue("id"), r.PathValue("sessionId"), principal) {
					a.fail(w, core.ErrNotFound)
					return
				}
			} else {
				valid = deploymentToken
			}
		}
		if !valid {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, 401, "unauthorized", "valid Manager bearer token required")
			return
		}
		next.ServeHTTP(w, r.WithContext(node.WithPrincipal(r.Context(), principal)))
	})
}

func (a *API) id(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if !core.ValidID(id) {
		writeError(w, 400, "invalid_request", "id must be a UUID")
		return "", false
	}
	return id, true
}

func (a *API) workspaces(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := core.ActorFromContext(ctx).User
	var items []workspacedomain.Workspace
	var err error
	if access.IsSiteAdmin(user.Role) {
		items, err = a.services.Workspace.Workspaces(ctx)
		if err == nil {
			permissions := access.PermissionsForWorkspace(user.Role, access.NoMemberRole)
			for i := range items {
				items[i] = workspacedomain.Present(items[i], permissions)
			}
		}
	} else if p := a.services.MemberWorkspaces; p != nil {
		items, err = p.MemberWorkspaces(ctx, user.ID)
	} else {
		err = core.ErrForbidden
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (a *API) tests(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	items, err := a.services.Tests.Tests(r.Context(), id)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (a *API) test(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	item, err := a.services.Tests.Test(r.Context(), id)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, item)
}

func (a *API) createRun(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	options, err := readRunOptions(w, r)
	if err != nil {
		a.fail(w, err)
		return
	}
	item, err := a.services.Runs.CreateRunWithOptions(r.Context(), id, options)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.engine.Wake()
	writeJSON(w, http.StatusAccepted, item)
}

func (a *API) run(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	item, err := a.services.Runs.Run(r.Context(), id)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, item)
}

func (a *API) cancel(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	item, err := a.services.Runs.Cancel(r.Context(), id)
	if err != nil {
		a.failManagement(w, r, core.ActorFromContext(r.Context()), err)
		return
	}
	if core.Terminal(item.Status) {
		a.engine.EndLiveRun(item.ID)
	}
	a.engine.Wake()
	writeJSON(w, 200, item)
}

func (a *API) upload(w http.ResponseWriter, r *http.Request) {
	a.ManagerAuth(http.HandlerFunc(a.uploadAuthorized)).ServeHTTP(w, r)
}

func (a *API) uploadAuthorized(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	attemptID, name := r.Header.Get("X-Attempt-Id"), r.PathValue("name")
	if !core.ValidID(attemptID) || !run.ValidArtifact(name) {
		writeError(w, 400, "invalid_request", "valid X-Attempt-Id and allowed artifact name required")
		return
	}
	limit := run.ArtifactLimit(name)
	if name == "author.json" {
		if resolver := a.services.ArtifactLimits; resolver != nil {
			var err error
			limit, err = resolver.AuthorArtifactLimit(r.Context(), id, attemptID)
			if err != nil {
				a.fail(w, err)
				return
			}
		}
	}
	if r.ContentLength > limit {
		writeError(w, 413, "artifact_too_large", fmt.Sprintf("artifact exceeds %d MiB", limit>>20))
		return
	}
	if err := a.services.Runs.UploadAllowed(r.Context(), id, attemptID, name); err != nil {
		a.fail(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	item, err := run.SaveUpload(a.artifacts, id, attemptID, name, r.Body, limit)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, 413, "artifact_too_large", fmt.Sprintf("artifact exceeds %d MiB", limit>>20))
		} else {
			a.fail(w, err)
		}
		return
	}
	if err := a.services.Runs.SaveArtifact(r.Context(), item); err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"name": name, "size": item.Size})
}

func (a *API) listArtifacts(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	items, err := a.services.Runs.ListArtifacts(r.Context(), id)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *API) artifact(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	if previewID, ok := customreport.PreviewArtifactID(name); ok {
		a.customReportPreviewPage(w, r, id, previewID, name)
		return
	}
	if !run.ValidArtifact(name) {
		writeError(w, 400, "invalid_request", "unsupported artifact name")
		return
	}
	item, err := a.services.Runs.Artifact(r.Context(), id, name)
	if err != nil {
		a.fail(w, err)
		return
	}
	if (name == "report.html" || name == run.CustomReportHTML) && a.redirectReport(w, r, id, name) {
		return
	}
	f, err := a.artifacts.Open(item.StorageKey)
	if err != nil {
		if os.IsNotExist(err) {
			writeError(w, 404, "not_found", "artifact file unavailable")
		} else {
			a.fail(w, err)
		}
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("ETag", `"`+item.SHA256+`"`)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, path.Base(name)))
	w.Header().Set("Referrer-Policy", "no-referrer")
	if name == "report.html" {
		content, err := run.ReportContent(f)
		if err != nil {
			a.fail(w, err)
			return
		}
		// Version the transformed representation to invalidate cached pre-shim reports.
		w.Header().Set("ETag", `"`+item.SHA256+`-storage-png-v1"`)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// Opaque sandbox origin prevents scripts in a report from accessing the SPA.
		w.Header().Set("Content-Security-Policy", "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src 'self' data: blob:; font-src data:; connect-src 'none'; frame-ancestors 'self'; base-uri 'none'; form-action 'none'")
		http.ServeContent(w, r, name, time.Time{}, content)
		return
	} else if name == run.CustomReportHTML {
		setCustomReportPageHeaders(w)
	} else if run.IsScreenshotArtifact(name) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	} else if run.IsEvidenceArtifact(name) {
		w.Header().Set("Content-Type", run.ArtifactContentType(name))
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, path.Base(name)))
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	} else {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	}
	http.ServeContent(w, r, name, info.ModTime(), f)
}

func (a *API) fail(w http.ResponseWriter, err error) {
	if writeManagementError(w, err) {
		return
	}
	var loginRequirement workspacedomain.LoginPrecondition
	switch {
	case errors.Is(err, core.ErrAgentUnavailable):
		writeNotice(w, 503, "gateway_unavailable", notice.GatewayUnavailable.Text())
	case errors.As(err, &loginRequirement):
		writeNotice(w, 409, string(loginRequirement), notice.LoginVerificationIncomplete.Text())
	case errors.Is(err, author.ErrContinuationBudget):
		writeNotice(w, 409, "continuation_budget_exhausted", notice.ContinuationBudgetExhausted.Text())
	case errors.Is(err, author.ErrContinuationUsage):
		writeNotice(w, 409, "continuation_usage_unavailable", notice.ContinuationUsageUnavailable.Text())
	case errors.Is(err, author.ErrSkillUnavailable):
		writeError(w, 503, "skill_unavailable", "The configured skill package is unavailable or incompatible")
	case errors.Is(err, author.ErrHistoryUnavailable):
		writeError(w, 409, "history_unavailable", "Conversation history is unavailable for this attempt")
	case errors.Is(err, workspacedomain.ErrScopeConfirmation):
		writeNotice(w, 409, "scope_confirmation_required", notice.ScopeConfirmationRequired.Text())
	case errors.Is(err, workspacedomain.ErrWorkspaceSetupIncomplete):
		writeNotice(w, 409, "workspace_setup_incomplete", notice.WorkspaceSetupIncomplete.Text())
	case errors.Is(err, run.ErrCustomReportNotConfigured):
		writeNotice(w, http.StatusConflict, "custom_report_not_configured", notice.CustomReportNotConfigured.Text())
	case errors.Is(err, customreport.ErrPreviewStale):
		writeNotice(w, http.StatusConflict, "custom_report_preview_stale", notice.CustomReportPreviewStale.Text())
	case errors.Is(err, customreport.ErrPreviewIncomplete):
		writeNotice(w, http.StatusConflict, "custom_report_preview_incomplete", notice.CustomReportPreviewIncomplete.Text())
	case errors.Is(err, author.ErrAuthorOffTopic):
		writeNotice(w, 422, "author_off_topic", notice.AuthorOffTopic.Text())
	case errors.Is(err, author.ErrAuthorClarification):
		writeNotice(w, 422, "author_clarification_required", notice.AuthorClarificationRequired.Text())
	case errors.Is(err, author.ErrAuthorPolicy):
		writeNotice(w, 503, "author_policy_unavailable", notice.AuthorPolicyUnavailable.Text())
	case errors.Is(err, author.ErrSimilarTestDecision):
		writeNotice(w, 409, "similar_test_decision_required", notice.SimilarTestDecisionRequired.Text())
	case errors.Is(err, workspacedomain.ErrCredentialUnavailable):
		writeError(w, 409, "credential_unavailable", "The current attempt or confirmed role is no longer available")
	case errors.Is(err, workspacedomain.ErrSecretsUnavailable):
		writeError(w, 503, "secrets_unavailable", "Workspace credential storage is unavailable")
	case errors.Is(err, workspacedomain.ErrSecurityUnavailable):
		writeError(w, 503, "security_unavailable", "Settings can be saved; restricted exploration and execution are not ready")
	case errors.Is(err, workspacedomain.ErrProposalRequired):
		w.Header().Set("Allow", "GET")
		writeError(w, 405, "proposal_required", "Workspace changes require a confirmed proposal")
	case errors.Is(err, core.ErrForbidden):
		writeClassified(w, 403, "forbidden", err)
	case errors.Is(err, access.ErrLastSuper):
		writeNotice(w, 409, "last_super_admin", notice.LastSuperAdmin.Text())
	case errors.Is(err, workspacedomain.ErrManagementRevision):
		writeNotice(w, 409, "stale_revision", notice.ManagementRevisionStale.Text())
	case errors.Is(err, workspacedomain.ErrArchiving):
		writeNotice(w, 409, "workspace_archiving", notice.WorkspaceArchiving.Text())
	case errors.Is(err, workspacedomain.ErrArchived):
		writeNotice(w, 409, "workspace_archived", notice.WorkspaceArchived.Text())
	case errors.Is(err, core.ErrNotFound):
		writeError(w, 404, "not_found", "resource not found")
	case errors.Is(err, core.ErrConflict):
		writeClassified(w, 409, "conflict", err)
	case errors.Is(err, core.ErrInvalid):
		writeClassified(w, 400, "invalid_request", err)
	default:
		a.log.Error("API request failed", "error", err)
		writeError(w, 500, "internal_error", "request failed")
	}
}

// addReason names the sentence in message. Clients translate by reason and fall
// back to message, so code stays unchanged for existing consumers.
func addReason(body map[string]any, text notice.Text) {
	if text.Code == "" {
		return
	}
	body["reason"] = text.Code
	if len(text.Params) > 0 {
		body["params"] = text.Params
	}
}

func writeNotice(w http.ResponseWriter, status int, code string, text notice.Text) {
	body := map[string]any{"code": code, "message": text.Message}
	addReason(body, text)
	writeJSON(w, status, map[string]any{"error": body})
}

// writeClassified keeps the full error text and names its cause when known.
func writeClassified(w http.ResponseWriter, status int, code string, err error) {
	body := map[string]any{"code": code, "message": err.Error()}
	var cause *notice.Error
	if errors.As(err, &cause) && cause.Error() == err.Error() {
		addReason(body, cause.Text)
	}
	writeJSON(w, status, map[string]any{"error": body})
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
