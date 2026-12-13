package main

import (
	"strings"
	"testing"
)

func TestGenerateCodeExtra(t *testing.T) {
	o := &outgoing{
		Method:   "POST",
		URL:      "https://api.example.com/users",
		Headers:  []kv{{Key: "X-Test", Value: "yes"}, {Key: "Content-Type", Value: "application/json"}},
		BodyType: "json",
		Body:     `{"name":"Ada"}`,
	}
	checks := map[string][]string{
		"java":       {"OkHttpClient", "addHeader(\"X-Test\", \"yes\")", "RequestBody.create", "application/json"},
		"csharp":     {"new HttpClient()", "TryAddWithoutValidation(\"X-Test\", \"yes\")", "StringContent", "application/json"},
		"php":        {"curl_init", "CURLOPT_HTTPHEADER", "Content-Type: application/json", "CURLOPT_POSTFIELDS"},
		"powershell": {"Invoke-WebRequest", "$headers = @{", "-ContentType 'application/json'", "$body"},
		"httpie":     {"POST 'https://api.example.com/users'", "--follow", "'X-Test: yes'", "--raw", "'Content-Type: application/json'"},
	}
	for lang, wants := range checks {
		code := generateCode(lang, o, true)
		if code == "" {
			t.Fatalf("%s generated nothing", lang)
		}
		for _, want := range wants {
			if !strings.Contains(code, want) {
				t.Fatalf("%s missing %q:\n%s", lang, want, code)
			}
		}
	}

	form := &outgoing{
		Method: "POST", URL: "https://api.example.com/form",
		BodyType: "form", Body: "a: 1\nb: 2",
	}
	formWants := map[string]string{
		"java":       "FormBody.Builder",
		"csharp":     "FormUrlEncodedContent",
		"php":        "http_build_query",
		"powershell": "$body = @{",
		"httpie":     "--form",
	}
	for lang, want := range formWants {
		if code := generateCode(lang, form, false); !strings.Contains(code, want) {
			t.Fatalf("%s form missing %q:\n%s", lang, want, code)
		}
	}

	multipart := &outgoing{
		Method: "POST", URL: "https://api.example.com/up",
		BodyType: "form-data",
		FormFields: []formField{
			{Key: "note", Value: "hi"},
			{Key: "file", IsFile: true, FilePath: "C:\\tmp\\a.txt"},
		},
	}
	multipartWants := map[string]string{
		"java":       "MultipartBody",
		"csharp":     "MultipartFormDataContent",
		"php":        "CURLFile",
		"powershell": "-Form $form",
		"httpie":     "--multipart",
	}
	for lang, want := range multipartWants {
		if code := generateCode(lang, multipart, false); !strings.Contains(code, want) {
			t.Fatalf("%s multipart missing %q:\n%s", lang, want, code)
		}
	}

	for _, lang := range []string{"java", "csharp", "php", "powershell", "httpie"} {
		if langLabel(lang) == lang {
			t.Fatalf("langLabel(%q) has no friendly label", lang)
		}
		if !containsString(codeLangs, lang) {
			t.Fatalf("codeLangs missing %q", lang)
		}
	}
}

// TestToOutgoingGraphQL: runner and code generation get the composed JSON body
// from a saved GraphQL request, not an empty body.
func TestToOutgoingGraphQL(t *testing.T) {
	m := newModel()
	freshTabs(m)
	s := savedRequest{
		Method: "POST", URL: "https://api.example.com/graphql",
		BodyType: "graphql", GqlQuery: "query { ping }", GqlVars: `{"id":1}`,
	}
	o := m.toOutgoing(s, true, nil)
	if o.BodyType != "json" || !strings.Contains(o.Body, "ping") || !strings.Contains(o.Body, "\"id\"") {
		t.Fatalf("graphql outgoing = %+v", o)
	}
}
