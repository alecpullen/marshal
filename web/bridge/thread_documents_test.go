package bridge

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func TestThreadDocumentVersions(t *testing.T) {
	fx := newThreadFixture(t)
	rec := fx.createThread(fx.projectA, "plan it", "req-doc-versions")
	store := fx.store()
	first, err := store.SaveDocument(rec.ID, "", contract.ThreadPlan, "Plan 1", "version one", 1, 0)
	if err != nil {
		t.Fatalf("SaveDocument v1: %v", err)
	}
	if first.Version != 1 || first.Bytes != len("version one") || first.SHA256 == "" {
		t.Fatalf("first document = %+v", first)
	}
	second, err := store.SaveDocument(rec.ID, first.ID, contract.ThreadPlan, "Plan 1", "version two", 1, 1)
	if err != nil {
		t.Fatalf("SaveDocument v2: %v", err)
	}
	if second.Version != 2 || second.Bytes != len("version two") {
		t.Fatalf("second document = %+v", second)
	}

	reopened, err := openThreadStore(fx.f.stateDir, func() time.Time { return fx.now })
	if err != nil {
		t.Fatalf("openThreadStore: %v", err)
	}
	v1, text1, err := reopened.Document(rec.ID, first.ID, 1)
	if err != nil {
		t.Fatalf("Document v1 after reopen: %v", err)
	}
	if v1.Version != 1 || text1 != "version one" {
		t.Fatalf("v1 = %+v %q", v1, text1)
	}
	v2, text2, err := reopened.Document(rec.ID, first.ID, 2)
	if err != nil {
		t.Fatalf("Document v2 after reopen: %v", err)
	}
	if v2.Version != 2 || text2 != "version two" {
		t.Fatalf("v2 = %+v %q", v2, text2)
	}
	newest, text, err := reopened.Document(rec.ID, first.ID, 0)
	if err != nil {
		t.Fatalf("Document newest after reopen: %v", err)
	}
	if newest.Version != 2 || text != "version two" {
		t.Fatalf("newest = %+v %q", newest, text)
	}
}

func TestThreadDocumentStaleSave(t *testing.T) {
	fx := newThreadFixture(t)
	rec := fx.createThread(fx.projectA, "plan it", "req-doc-stale")
	store := fx.store()
	doc, err := store.SaveDocument(rec.ID, "", contract.ThreadSpec, "Spec", "first", 0, 0)
	if err != nil {
		t.Fatalf("SaveDocument: %v", err)
	}
	if _, err := store.SaveDocument(rec.ID, doc.ID, contract.ThreadSpec, "Spec", "second", 0, 0); !errors.Is(err, errThreadDocumentStale) {
		t.Fatalf("stale save error = %v, want errThreadDocumentStale", err)
	}
	if _, err := store.SaveDocument(rec.ID, doc.ID, contract.ThreadSpec, "Spec", "second", 0, doc.Version+1); !errors.Is(err, errThreadDocumentStale) {
		t.Fatalf("future expected error = %v, want errThreadDocumentStale", err)
	}
}

func TestThreadDocumentRefusals(t *testing.T) {
	fx := newThreadFixture(t)
	rec := fx.createThread(fx.projectA, "plan it", "req-doc-refuse")
	store := fx.store()
	if _, err := store.SaveDocument(rec.ID, "", contract.ThreadSpec, "Spec", "spec text", 0, 0); err != nil {
		t.Fatalf("save spec: %v", err)
	}
	if _, err := store.SaveDocument(rec.ID, "", contract.ThreadPlan, "Plan 1", "plan text", 1, 0); err != nil {
		t.Fatalf("save plan: %v", err)
	}
	overLimit := strings.Repeat("a", threadDocumentLimit+1)
	cases := []struct {
		name  string
		kind  contract.ThreadDocumentKind
		title string
		text  string
		order int
	}{
		{"unknown kind", contract.ThreadDocumentKind("other"), "T", "text", 1},
		{"blank title", contract.ThreadSpec, "   ", "text", 0},
		{"long title", contract.ThreadSpec, strings.Repeat("t", threadDocumentTitleMax+1), "text", 0},
		{"blank text", contract.ThreadPlan, "T", "   ", 1},
		{"long text", contract.ThreadPlan, "T", overLimit, 1},
		{"not utf8", contract.ThreadPlan, "T", string([]byte{0xff, 0xfe}), 1},
		{"second spec", contract.ThreadSpec, "Another spec", "text", 0},
		{"plan without order", contract.ThreadPlan, "No order", "text", 0},
		{"duplicate order", contract.ThreadPlan, "Same order", "text", 1},
	}
	for _, tc := range cases {
		_, err := store.SaveDocument(rec.ID, "", tc.kind, tc.title, tc.text, tc.order, 0)
		if !errors.Is(err, errThreadDocument) {
			t.Errorf("%s: error = %v, want errThreadDocument", tc.name, err)
		}
	}
}

func TestThreadDocumentOrder(t *testing.T) {
	fx := newThreadFixture(t)
	rec := fx.createThread(fx.projectA, "plan it", "req-doc-order")
	store := fx.store()
	plan3, err := store.SaveDocument(rec.ID, "", contract.ThreadPlan, "Plan 3", "three", 3, 0)
	if err != nil {
		t.Fatalf("save plan 3: %v", err)
	}
	plan1, err := store.SaveDocument(rec.ID, "", contract.ThreadPlan, "Plan 1", "one", 1, 0)
	if err != nil {
		t.Fatalf("save plan 1: %v", err)
	}
	spec, err := store.SaveDocument(rec.ID, "", contract.ThreadSpec, "Spec", "spec", 0, 0)
	if err != nil {
		t.Fatalf("save spec: %v", err)
	}
	docs, err := store.Documents(rec.ID)
	if err != nil {
		t.Fatalf("Documents: %v", err)
	}
	if len(docs) != 3 {
		t.Fatalf("documents = %+v, want 3", docs)
	}
	if docs[0].ID != spec.ID || docs[1].ID != plan1.ID || docs[2].ID != plan3.ID {
		t.Fatalf("document order = [%s %s %s], want spec, plan 1, plan 3", docs[0].Title, docs[1].Title, docs[2].Title)
	}
	for _, doc := range docs[:1] {
		if doc.Order != 0 {
			t.Fatalf("spec order = %d, want 0", doc.Order)
		}
	}
}

func TestThreadDocumentRemoveKeepsVersions(t *testing.T) {
	fx := newThreadFixture(t)
	rec := fx.createThread(fx.projectA, "plan it", "req-doc-remove")
	store := fx.store()
	doc, err := store.SaveDocument(rec.ID, "", contract.ThreadPlan, "Plan 1", "one", 1, 0)
	if err != nil {
		t.Fatalf("save plan: %v", err)
	}
	if err := store.RemoveDocument(rec.ID, doc.ID); err != nil {
		t.Fatalf("RemoveDocument: %v", err)
	}
	docs, err := store.Documents(rec.ID)
	if err != nil {
		t.Fatalf("Documents after remove: %v", err)
	}
	if len(docs) != 0 {
		t.Fatalf("documents after remove = %+v, want none", docs)
	}
	versionPath := filepath.Join(store.dir, rec.ID, threadDocumentsDirName, doc.ID, "v1.md")
	if _, err := os.Stat(versionPath); err != nil {
		t.Fatalf("version file after remove: %v", err)
	}
	_, text, err := store.Document(rec.ID, doc.ID, 1)
	if err != nil {
		t.Fatalf("Document after remove: %v", err)
	}
	if text != "one" {
		t.Fatalf("text after remove = %q, want one", text)
	}
}

func TestThreadRestartNoticeMentionsDocuments(t *testing.T) {
	with := composeThreadNotice([]string{"earlier"}, "next", true)
	if !strings.Contains(with, "Its documents are saved. Read them with thread_documents and thread_read_document.") {
		t.Fatalf("restart notice with documents = %q", with)
	}
	without := composeThreadNotice([]string{"earlier"}, "next", false)
	if strings.Contains(without, "Its documents are saved") {
		t.Fatalf("restart notice without documents = %q", without)
	}
}

func TestThreadDocumentRoutes(t *testing.T) {
	fx := newThreadFixture(t)
	recA := fx.createThread(fx.projectA, "thread a", "req-doc-routes-a")
	recB := fx.createThread(fx.projectA, "thread b", "req-doc-routes-b")
	store := fx.store()
	docA, err := store.SaveDocument(recA.ID, "", contract.ThreadSpec, "Spec A", "spec a", 0, 0)
	if err != nil {
		t.Fatalf("save doc A: %v", err)
	}
	docB, err := store.SaveDocument(recB.ID, "", contract.ThreadSpec, "Spec B", "spec b", 0, 0)
	if err != nil {
		t.Fatalf("save doc B: %v", err)
	}

	listRec := doReq(t, fx.srv, http.MethodGet, "/api/threads/"+recA.ID+"/documents", nil, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET documents = %d %s", listRec.Code, listRec.Body.String())
	}
	var list contract.ThreadDocuments
	decodeBody(t, listRec, &list)
	if len(list.Documents) != 1 || list.Documents[0].ID != docA.ID {
		t.Fatalf("documents list = %+v", list.Documents)
	}

	getRec := doReq(t, fx.srv, http.MethodGet, "/api/threads/"+recA.ID+"/documents/"+docA.ID, nil, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET document = %d %s", getRec.Code, getRec.Body.String())
	}
	var docBody contract.ThreadDocumentText
	decodeBody(t, getRec, &docBody)
	if docBody.Text != "spec a" || docBody.Document.ID != docA.ID {
		t.Fatalf("document body = %+v", docBody)
	}

	if got := doReq(t, fx.srv, http.MethodGet, "/api/threads/"+recA.ID+"/documents/"+url.PathEscape("../"+recB.ID), nil, nil); got.Code != http.StatusNotFound {
		t.Fatalf("ID with ../ = %d %s, want 404", got.Code, got.Body.String())
	}
	if got := doReq(t, fx.srv, http.MethodGet, "/api/threads/"+recA.ID+"/documents/"+docB.ID, nil, nil); got.Code != http.StatusNotFound {
		t.Fatalf("another thread's document = %d %s, want 404", got.Code, got.Body.String())
	}
}
