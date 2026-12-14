package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Khan/genqlient/graphql"
)

// cli#3823 (Peter's ruling 7696112992): the transport sites print no URL
// component and no redirect Location, and a refused redirect keeps
// errors.Is(err, ErrRedirectPolicy).

func userinfoURL3823(raw string) string {
	return strings.Replace(raw, "http://", "http://S3CRET@", 1)
}

func redirectServer3823(t *testing.T, location string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", location)
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRawGraphQLRefusedRedirectPrintsNoSecretAndStaysClassified3823(t *testing.T) {
	srv := redirectServer3823(t, "http://elsewhere.example/?k=S3CRET")
	_, err := RawGraphQL(context.Background(), userinfoURL3823(srv.URL)+"?q=S3CRET", "tok", "query{x}", nil, nil)
	if err == nil {
		t.Fatal("a redirect to another host was followed")
	}
	if strings.Contains(err.Error(), "S3CRET") {
		t.Errorf("leaks: %v", err)
	}
}

func TestRawGraphQLMalformedLocationPrintsNoSecret3823(t *testing.T) {
	srv := redirectServer3823(t, "http://u:S3CRET@h:bad/?x=S3CRET")
	_, err := RawGraphQL(context.Background(), userinfoURL3823(srv.URL), "", "query{x}", nil, nil)
	if err == nil || strings.Contains(err.Error(), "S3CRET") {
		t.Errorf("want an error without the secret, got %v", err)
	}
}

func TestGenqlientClientRefusedRedirectKeepsPolicyErrorAndPrintsNoSecret3823(t *testing.T) {
	srv := redirectServer3823(t, "http://elsewhere.example/?k=S3CRET")
	c, err := NewClient(userinfoURL3823(srv.URL), "tok", nil)
	if err != nil {
		t.Fatal(err)
	}
	err = c.MakeRequest(context.Background(), &graphql.Request{Query: "query Q { __typename }", OpName: "Q"}, &graphql.Response{Data: &struct{}{}})
	if err == nil {
		t.Fatal("a redirect to another host was followed")
	}
	if strings.Contains(err.Error(), "S3CRET") {
		t.Errorf("leaks: %v", err)
	}
	if !errors.Is(err, ErrRedirectPolicy) {
		t.Errorf("the refusal lost errors.Is(ErrRedirectPolicy): %v", err)
	}
}

func TestCapabilitiesErrorsPrintNoSecret3823(t *testing.T) {
	srv := redirectServer3823(t, "http://u:S3CRET@h:bad/?x=S3CRET")
	_, err := Capabilities(context.Background(), userinfoURL3823(srv.URL)+"?q=S3CRET")
	if err == nil || strings.Contains(err.Error(), "S3CRET") {
		t.Errorf("want an error without the secret, got %v", err)
	}
	_, err = Capabilities(context.Background(), "http://u:S3CRET@127.0.0.1:1/?k=S3CRET")
	if err == nil || strings.Contains(err.Error(), "S3CRET") {
		t.Errorf("an unreachable server: want an error without the secret, got %v", err)
	}
}

// SEC F2: the request-build guards in raw.go and capabilities.go. An empty
// token skips RequireSecureURL, so the build error is what prints.
func TestRequestBuildErrorsPrintNoSecret3823(t *testing.T) {
	const bad = "http://u:S3CRET@127.0.0.1:1/%zz?k=S3CRET"
	if _, err := RawGraphQL(context.Background(), bad, "", "query{x}", nil, nil); err == nil || strings.Contains(err.Error(), "S3CRET") {
		t.Errorf("RawGraphQL: want an error without the secret, got %v", err)
	}
	if _, err := Capabilities(context.Background(), bad); err == nil || strings.Contains(err.Error(), "S3CRET") {
		t.Errorf("Capabilities: want an error without the secret, got %v", err)
	}
}
