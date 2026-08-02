package admin

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/yourname/notifyrelay/internal/httpapi/response"
	"github.com/yourname/notifyrelay/internal/providers"
	"github.com/yourname/notifyrelay/internal/templates"
)

type templateRequest struct {
	Name                string                         `json:"name"`
	ProviderType        string                         `json:"provider_type"`
	Format              string                         `json:"format"`
	SubjectTemplate     string                         `json:"subject_template"`
	TitleTemplate       string                         `json:"title_template"`
	BodyTemplate        string                         `json:"body_template"`
	ExtraTemplateFields map[string]string              `json:"extra_template_fields"`
	VariableDefinitions []templates.VariableDefinition `json:"variable_definitions"`
	Enabled             *bool                          `json:"enabled,omitempty"`
}
type previewRequest struct {
	ProviderType string                    `json:"provider_type"`
	Draft        templateRequest           `json:"draft"`
	Message      templates.TemplateMessage `json:"message"`
}

func (r templateRequest) input() templates.Input {
	return templates.Input{Name: r.Name, ProviderType: r.ProviderType, Draft: templates.Draft{Format: r.Format, SubjectTemplate: r.SubjectTemplate, TitleTemplate: r.TitleTemplate, BodyTemplate: r.BodyTemplate, ExtraTemplateFields: r.ExtraTemplateFields, VariableDefinitions: r.VariableDefinitions}, Enabled: r.Enabled}
}
func (h *Handler) listTemplates(w http.ResponseWriter, r *http.Request) {
	items, err := h.templates.List(r.Context())
	if err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]any{"items": items})
}
func (h *Handler) getTemplate(w http.ResponseWriter, r *http.Request) {
	item, err := h.templates.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		h.templateError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, item)
}
func (h *Handler) createTemplate(w http.ResponseWriter, r *http.Request) {
	var request templateRequest
	if !decode(w, r, &request) {
		return
	}
	item, err := h.templates.Create(r.Context(), request.input(), h.templateActor(r))
	if err != nil {
		h.templateError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusCreated, item)
}
func (h *Handler) updateTemplate(w http.ResponseWriter, r *http.Request) {
	var request templateRequest
	if !decode(w, r, &request) {
		return
	}
	item, err := h.templates.Update(r.Context(), chi.URLParam(r, "id"), request.input(), h.templateActor(r))
	if err != nil {
		h.templateError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, item)
}
func (h *Handler) cloneTemplate(w http.ResponseWriter, r *http.Request) {
	item, err := h.templates.Clone(r.Context(), chi.URLParam(r, "id"), h.templateActor(r))
	if err != nil {
		h.templateError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusCreated, item)
}
func (h *Handler) archiveTemplate(w http.ResponseWriter, r *http.Request) {
	if err := h.templates.Archive(r.Context(), chi.URLParam(r, "id"), h.templateActor(r)); err != nil {
		h.templateError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]bool{"archived": true})
}
func (h *Handler) deleteTemplate(w http.ResponseWriter, r *http.Request) {
	if err := h.templates.Delete(r.Context(), chi.URLParam(r, "id"), h.templateActor(r)); err != nil {
		h.templateError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]bool{"deleted": true})
}
func (h *Handler) previewTemplate(w http.ResponseWriter, r *http.Request) {
	var request previewRequest
	if !decode(w, r, &request) {
		return
	}
	result, err := h.templates.Preview(r.Context(), request.ProviderType, request.Draft.input().Draft, request.Message)
	if err != nil {
		h.templateError(w, r, err)
		return
	}
	if err := h.auth.RecordAdminAudit(r.Context(), currentSession(r), "template.preview", "template", "draft", h.client(r), map[string]any{"provider_type": request.ProviderType}); err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, http.StatusOK, result)
}
func (h *Handler) analyzeTemplate(w http.ResponseWriter, r *http.Request) {
	var request templateRequest
	if !decode(w, r, &request) {
		return
	}
	names, err := h.templates.Analyze(request.input().Draft)
	if err != nil {
		h.templateError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]any{"variables": names})
}
func (h *Handler) templateActor(r *http.Request) templates.Actor {
	session, client := currentSession(r), h.client(r)
	return templates.Actor{ID: session.UserID, RequestID: client.RequestID, IPAddress: client.IPAddress}
}
func (h *Handler) templateError(w http.ResponseWriter, r *http.Request, err error) {
	var validation providers.ValidationErrors
	switch {
	case errors.Is(err, templates.ErrNotFound):
		apiError(w, r, http.StatusNotFound, "NOT_FOUND", "模板不存在")
	case errors.Is(err, templates.ErrArchived):
		apiError(w, r, http.StatusConflict, "TEMPLATE_ARCHIVED", "归档模板不允许此操作")
	case errors.Is(err, templates.ErrBuiltin):
		apiError(w, r, http.StatusConflict, "BUILTIN_TEMPLATE_IMMUTABLE", "内置模板请先克隆后编辑")
	case errors.Is(err, templates.ErrReferenced):
		apiError(w, r, http.StatusConflict, "TEMPLATE_REFERENCED", "模板仍被路由或投递历史引用，无法永久删除")
	case errors.Is(err, templates.ErrNotArchived):
		apiError(w, r, http.StatusConflict, "TEMPLATE_NOT_ARCHIVED", "请先归档模板，再执行永久删除")
	case errors.Is(err, templates.ErrVersionConflict):
		apiError(w, r, http.StatusConflict, "TEMPLATE_VERSION_CONFLICT", "模板已被其他请求更新，请刷新后重试")
	case errors.Is(err, templates.ErrInvalid):
		apiError(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "模板字段不合法")
	case errors.Is(err, templates.ErrRender):
		apiError(w, r, http.StatusUnprocessableEntity, "TEMPLATE_RENDER_FAILED", err.Error())
	case errors.As(err, &validation):
		response.Error(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "模板字段不合法", validation)
	default:
		internalError(w, r)
	}
}
