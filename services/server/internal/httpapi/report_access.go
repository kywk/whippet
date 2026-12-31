package httpapi

import (
	"crypto/sha256"
	"net/http"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/customreport"
	"github.com/whippet/whippet/services/server/internal/notice"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
)

// Opaque report documents cannot send SameSite cookies on their relative PNG
// requests. Moving the report beneath a short-lived, Run-bound path keeps the
// HTML and its relative references intact without relaxing the report sandbox.
func (a *API) redirectReport(w http.ResponseWriter, r *http.Request, runID, name string) bool {
	cookie, presented := adminCookie(r)
	if !presented || r.Method != http.MethodGet || r.PathValue("reportGrant") != "" {
		return false
	}
	proof, ok := a.adminSessions.ReportGrant(cookie, runID, time.Now())
	if !ok {
		writeNotice(w, http.StatusUnauthorized, "unauthorized", notice.SignInRequired.Text())
		return true
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, "/api/runs/"+runID+"/report-view/"+proof+"/"+name, http.StatusTemporaryRedirect)
	return true
}

func (a *API) reportView(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	name := r.PathValue("name")
	_, preview := customreport.PreviewArtifactID(name)
	if name == "report.html" || name == rundomain.CustomReportHTML || preview {
		a.workspaceAPI(workspaceByRun, core.UseTests, a.reportViewPage)(w, r)
		return
	}
	a.reportViewAttachment(w, r)
}

func (a *API) reportViewPage(w http.ResponseWriter, r *http.Request) {
	sessionCookie, presented := adminCookie(r)
	runID := r.PathValue("id")
	_, originHash, valid := a.adminSessions.ReadReportGrant(r.PathValue("reportGrant"), runID, time.Now())
	if presented && r.Method == http.MethodGet && (!valid || sha256.Sum256([]byte(sessionCookie)) != originHash) {
		http.Redirect(w, r, "/api/runs/"+runID+"/artifacts/"+r.PathValue("name"), http.StatusTemporaryRedirect)
		return
	}
	a.artifact(w, r)
}

func (a *API) reportViewAttachment(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !rundomain.IsScreenshotArtifact(name) && !rundomain.IsEvidenceArtifact(name) {
		a.fail(w, core.ErrNotFound)
		return
	}
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	if len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values("X-Whippet-Admin-Token")) != 0 {
		a.fail(w, core.ErrForbidden)
		return
	}
	session, originHash, valid := a.adminSessions.ReadReportGrant(r.PathValue("reportGrant"), id, time.Now())
	cookie, presented := adminCookie(r)
	if !valid || (presented && sha256.Sum256([]byte(cookie)) != originHash) {
		writeNotice(w, http.StatusUnauthorized, "unauthorized", notice.ReportLinkExpired.Text())
		return
	}
	users := a.services.Users
	if users == nil {
		a.fail(w, core.ErrForbidden)
		return
	}
	user, err := users.PlatformUser(r.Context(), session.UserID)
	if err != nil {
		a.fail(w, err)
		return
	}
	if _, err = a.scopeWorkspace(r, core.Actor{User: user}, workspaceByRun, core.UseTests); err != nil {
		a.fail(w, err)
		return
	}
	a.artifact(w, r)
}
