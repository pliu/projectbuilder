package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pliu/projectbuilder/internal/control"
	"github.com/pliu/projectbuilder/internal/project"
)

const (
	maxBody    = 8 << 20 // bytes of a request
	eventsPage = 100     // entries of a timeline page
)

// api translates between HTTP and the control service.
type api struct{ Deps }

func (a *api) routes(mux *http.ServeMux) {
	handle := func(pattern string, h func(http.ResponseWriter, *http.Request) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if err := h(w, r); err != nil {
				a.fail(w, r, err)
			}
		})
	}
	handle("GET /api/meta", func(w http.ResponseWriter, r *http.Request) error {
		return respond(w, http.StatusOK, newMeta(a.Control.Meta()))
	})
	handle("GET /api/events", a.live)
	handle("POST /api/agents/{name}/lift-hold", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := readBody[struct{}](w, r); err != nil {
			return err
		}
		if err := a.Control.LiftHold(r.Context(), r.PathValue("name")); err != nil {
			return err
		}
		return respond(w, http.StatusOK, struct{}{})
	})
	handle("GET /api/projects", func(w http.ResponseWriter, r *http.Request) error {
		return respondEach(w, newSummary)(a.Control.Projects(r.Context()))
	})
	handle("POST /api/delivery-preview", func(w http.ResponseWriter, r *http.Request) error {
		b, err := readBody[CreateProjectRequest](w, r)
		if err != nil {
			return err
		}
		kind, repo := a.Control.Preview(b.newProject())
		return respond(w, http.StatusOK, DeliveryPreview{Kind: kind, Repository: repo})
	})
	handle("POST /api/projects", a.create)
	handle("GET /api/projects/{id}", func(w http.ResponseWriter, r *http.Request) error {
		return a.project(w, r, http.StatusOK, r.PathValue("id"))
	})
	handle("PATCH /api/projects/{id}", action(a, func(ctx context.Context, id string, b EditRequest) error {
		return a.Control.UpdateDetails(ctx, id, control.Edit(b))
	}))
	handle("POST /api/projects/{id}/answers", action(a, func(ctx context.Context, id string, b AnswersRequest) error {
		return a.Control.Do(ctx, id, project.SubmitAnswers(b))
	}))
	handle("POST /api/projects/{id}/product_review", action(a, func(ctx context.Context, id string, b ProductReviewRequest) error {
		return a.Control.Do(ctx, id, project.DecideProductReview(b))
	}))
	handle("POST /api/projects/{id}/improve", action(a, func(ctx context.Context, id string, b Improve) error {
		return a.Control.Do(ctx, id, project.Improve{Version: b.Version, Operation: b.Operation, Settings: project.ImprovementSettings(b.Settings), Proposal: b.Proposal, Text: b.Text, Items: each(b.Items, func(v Selection) project.Selection { return project.Selection(v) })})
	}))
	handle("GET /api/projects/{id}/screenshots/{name}", func(w http.ResponseWriter, r *http.Request) error {
		data, err := a.Control.Screenshot(r.Context(), r.PathValue("id"), r.PathValue("name"))
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "image/png")
		_, err = w.Write(data)
		return err
	})
	handle("POST /api/projects/{id}/continue", action(a, func(ctx context.Context, id string, b ContinueRequest) error {
		return a.Control.Do(ctx, id, project.Continue(b))
	}))
	handle("POST /api/projects/{id}/approve", action(a, func(ctx context.Context, id string, b ApproveRequest) error {
		return a.Control.Do(ctx, id, project.Approve{Revision: b.Revision, Hashes: b.Hashes})
	}))
	handle("POST /api/projects/{id}/feedback", action(a, func(ctx context.Context, id string, b FeedbackRequest) error {
		comments := each(b.Comments, func(c CommentRequest) project.NewComment { return project.NewComment(c) })
		return a.Control.Do(ctx, id, project.RequestChanges{Revision: b.Revision, Comments: comments})
	}))
	handle("POST /api/projects/{id}/pause", action(a, func(ctx context.Context, id string, _ struct{}) error {
		return a.Control.Do(ctx, id, project.Pause{})
	}))
	handle("POST /api/projects/{id}/resume", action(a, func(ctx context.Context, id string, _ struct{}) error {
		return a.Control.Do(ctx, id, project.Resume{})
	}))
	handle("POST /api/projects/{id}/discard_work", action(a, func(ctx context.Context, id string, b DiscardWorkRequest) error {
		return a.Control.Do(ctx, id, project.DiscardWork{Version: b.Version})
	}))
	handle("POST /api/projects/{id}/retry", action(a, func(ctx context.Context, id string, b RetryRequest) error {
		return a.Control.Do(ctx, id, project.Retry(b))
	}))
	handle("POST /api/projects/{id}/cancel", action(a, func(ctx context.Context, id string, b BuildRequest) error {
		return a.Control.Do(ctx, id, project.Cancel(b))
	}))
	handle("POST /api/projects/{id}/finish_local", action(a, func(ctx context.Context, id string, b BuildRequest) error {
		return a.Control.Do(ctx, id, project.FinishLocal(b))
	}))
	handle("GET /api/projects/{id}/designs/{revision}/{path...}", a.design)
	handle("GET /api/projects/{id}/tasks/{number}", a.task)
	handle("GET /api/projects/{id}/history", func(w http.ResponseWriter, r *http.Request) error {
		return respondEach(w, newHistoryEntry)(a.Control.History(r.Context(), r.PathValue("id")))
	})
	handle("GET /api/projects/{id}/runs", func(w http.ResponseWriter, r *http.Request) error {
		return respondEach(w, newRun)(a.Control.Runs(r.Context(), r.PathValue("id")))
	})
	handle("GET /api/projects/{id}/events", func(w http.ResponseWriter, r *http.Request) error {
		before, err := number(r.URL.Query().Get("before"), "before")
		if err != nil {
			return err
		}
		return respondEach(w, newEvent)(a.Control.Events(r.Context(), r.PathValue("id"), before, eventsPage))
	})
	handle("GET /api/runs/{id}", func(w http.ResponseWriter, r *http.Request) error {
		prompt, err := a.Control.Prompt(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return respond(w, http.StatusOK, RunDetails{Prompt: prompt})
	})
	handle("GET /api/runs/{id}/log", a.runLog)
	handle("/api/", func(http.ResponseWriter, *http.Request) error { return control.ErrNotFound })
}

// action returns a handler that reads a request body, carries out the command, and
// answers with the updated project.
func action[T any](a *api, do func(ctx context.Context, id string, body T) error) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		body, err := readBody[T](w, r)
		if err != nil {
			return err
		}
		id := r.PathValue("id")
		if err := do(r.Context(), id, *body); err != nil {
			return err
		}
		return a.project(w, r, http.StatusOK, id)
	}
}

func (b CreateProjectRequest) newProject() control.NewProject {
	return control.NewProject{ExpectedDelivery: b.ExpectedDelivery, PullRequest: b.PullRequest, Draft: project.Draft{
		Improvement: (*project.ImprovementSettings)(b.Improvement), Details: project.Details{Name: b.Name, Notes: b.Notes}, Brief: b.Brief,
		Source: b.Source.Kind, RepoURL: b.Source.URL, BaseBranch: b.Source.BaseBranch, Agents: project.Agents(b.Agents),
	}}
}

func (a *api) create(w http.ResponseWriter, r *http.Request) error {
	b, err := readBody[CreateProjectRequest](w, r)
	if err != nil {
		return err
	}
	id, err := a.Control.Create(r.Context(), b.newProject())
	if err != nil {
		return err
	}
	w.Header().Set("Location", "/api/projects/"+id)
	return a.project(w, r, http.StatusCreated, id)
}

func (a *api) project(w http.ResponseWriter, r *http.Request, status int, id string) error {
	p, err := a.Control.Project(r.Context(), id)
	if err != nil {
		return err
	}
	return respond(w, status, newProject(p))
}

func (a *api) design(w http.ResponseWriter, r *http.Request) error {
	revision, err := strconv.Atoi(r.PathValue("revision"))
	if err != nil {
		return control.ErrNotFound
	}
	text, err := a.Control.Design(r.Context(), r.PathValue("id"), revision, r.PathValue("path"))
	if err != nil {
		return err
	}
	w.Header().Set("X-Document-Hash", text.Hash)
	respondText(w, text.Text)
	return nil
}

func (a *api) task(w http.ResponseWriter, r *http.Request) error {
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		return control.ErrNotFound
	}
	t, err := a.Control.Task(r.Context(), r.PathValue("id"), n)
	if err != nil {
		return err
	}
	return respond(w, http.StatusOK, newTaskDetails(t))
}

// nextOffset is the header that says where to continue reading a log.
const nextOffset = "X-Next-Offset"

func (a *api) runLog(w http.ResponseWriter, r *http.Request) error {
	offset, err := number(r.URL.Query().Get("offset"), "offset")
	if err != nil {
		return err
	}
	text, next, err := a.Control.Log(r.Context(), r.PathValue("id"), offset)
	if err != nil {
		return err
	}
	w.Header().Set(nextOffset, strconv.FormatInt(next, 10))
	respondText(w, text)
	return nil
}

// number reads a query parameter, which is 0 if it is missing.
func number(text, field string) (int64, error) {
	if text == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil || n < 0 {
		return 0, &project.InvalidError{Fields: map[string]string{field: "must be a whole number of at least 0"}}
	}
	return n, nil
}

// errBody is a request body that can't be read. Its details are for the client.
var errBody = errors.New("the request body is not acceptable")

// readBody reads a JSON object into a struct.
func readBody[T any](w http.ResponseWriter, r *http.Request) (*T, error) {
	var body *T // stays nil for null
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	d.DisallowUnknownFields()
	if err := d.Decode(&body); err == io.EOF {
		return nil, fmt.Errorf("%w: it is empty", errBody)
	} else if _, large := errors.AsType[*http.MaxBytesError](err); large {
		return nil, fmt.Errorf("%w: it is larger than %d MB", errBody, maxBody>>20)
	} else if err != nil {
		return nil, fmt.Errorf("%w: %s", errBody, strings.TrimPrefix(err.Error(), "json: "))
	}
	if body == nil {
		return nil, fmt.Errorf("%w: it is not an object", errBody)
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, fmt.Errorf("%w: something follows the JSON value", errBody)
	}
	return body, nil
}

func respond(w http.ResponseWriter, status int, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(b, '\n')) // the client may be gone
	return nil
}

// respondEach returns a function that converts and sends a list, or passes on the
// error that came with it.
func respondEach[T, U any](w http.ResponseWriter, convert func(T) U) func([]T, error) error {
	return func(list []T, err error) error {
		if err != nil {
			return err
		}
		return respond(w, http.StatusOK, each(list, convert))
	}
}

func respondText(w http.ResponseWriter, text []byte) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write(text)
}

// fail sends an error in the documented form.
func (a *api) fail(w http.ResponseWriter, r *http.Request, err error) {
	invalid, isInvalid := errors.AsType[*project.InvalidError](err)
	switch {
	case isInvalid:
		respondError(w, http.StatusBadRequest, "invalid", "Some of the input is not valid.", invalid.Fields)
	case errors.Is(err, errBody):
		respondError(w, http.StatusBadRequest, "invalid", sentence(err.Error()), nil)
	case errors.Is(err, project.ErrConflict):
		respondError(w, http.StatusConflict, "conflict", sentence(strings.TrimPrefix(err.Error(), project.ErrConflict.Error()+": ")), nil)
	case errors.Is(err, control.ErrNotFound):
		respondError(w, http.StatusNotFound, "not_found", "There is nothing at this address.", nil)
	default:
		if r.Context().Err() == nil {
			a.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		}
		respondError(w, http.StatusInternalServerError, "internal", "Something went wrong on the server. Its log has the details.", nil)
	}
}

func respondError(w http.ResponseWriter, status int, code, message string, fields map[string]string) {
	if fields == nil {
		fields = map[string]string{}
	}
	_ = respond(w, status, ErrorResponse{Error: ErrorDetails{Code: code, Message: message, Fields: fields}})
}

// sentence turns an error's text into a sentence.
func sentence(s string) string {
	first, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(first)) + strings.TrimSuffix(s[n:], ".") + "."
}
