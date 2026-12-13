package main

import (
	"fmt"
	"strconv"
	"strings"
)

// codeContentType is the content type the generated request sends: the user's
// explicit header wins, otherwise the body mode supplies the conventional one.
func codeContentType(o *outgoing) string {
	for _, h := range o.Headers {
		if !h.Disabled && strings.EqualFold(h.Key, "Content-Type") && strings.TrimSpace(h.Value) != "" {
			return h.Value
		}
	}
	switch o.BodyType {
	case "json":
		return "application/json"
	case "text":
		return "text/plain"
	case "form":
		return "application/x-www-form-urlencoded"
	}
	return ""
}

// codeHeaderRows drops disabled rows and Content-Type, which the body builder
// owns (a duplicate header would be sent otherwise).
func codeHeaderRows(o *outgoing) []kv {
	var out []kv
	for _, h := range o.Headers {
		if h.Key == "" || h.Disabled || strings.EqualFold(h.Key, "Content-Type") {
			continue
		}
		out = append(out, h)
	}
	return out
}

func phpQuote(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "'", "\\'")
	return "'" + s + "'"
}

func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func javaCode(o *outgoing) string {
	var b strings.Builder
	b.WriteString("import okhttp3.*;\nimport java.io.File;\n\n")
	b.WriteString("OkHttpClient client = new OkHttpClient();\n")
	bodyArg := "null"
	switch o.BodyType {
	case "form-data":
		b.WriteString("MultipartBody.Builder form = new MultipartBody.Builder().setType(MultipartBody.FORM);\n")
		for _, f := range o.FormFields {
			if f.Disabled || f.Key == "" {
				continue
			}
			if f.IsFile {
				fmt.Fprintf(&b, "form.addFormDataPart(%s, %s, RequestBody.create(new File(%s), MediaType.parse(\"application/octet-stream\")));\n",
					strconv.Quote(f.Key), strconv.Quote(baseName(f.FilePath)), strconv.Quote(f.FilePath))
			} else {
				fmt.Fprintf(&b, "form.addFormDataPart(%s, %s);\n", strconv.Quote(f.Key), strconv.Quote(f.Value))
			}
		}
		b.WriteString("RequestBody body = form.build();\n")
		bodyArg = "body"
	case "form":
		b.WriteString("FormBody.Builder form = new FormBody.Builder();\n")
		for _, f := range parseBulkLines(o.Body) {
			fmt.Fprintf(&b, "form.add(%s, %s);\n", strconv.Quote(f.Key), strconv.Quote(f.Value))
		}
		b.WriteString("RequestBody body = form.build();\n")
		bodyArg = "body"
	case "json", "text":
		if o.Body != "" {
			fmt.Fprintf(&b, "RequestBody body = RequestBody.create(%s, MediaType.parse(%s));\n",
				strconv.Quote(o.Body), strconv.Quote(codeContentType(o)))
			bodyArg = "body"
		}
	}
	fmt.Fprintf(&b, "Request request = new Request.Builder()\n    .url(%s)\n    .method(%s, %s)\n",
		strconv.Quote(finalURL(o)), strconv.Quote(strings.ToUpper(o.Method)), bodyArg)
	for _, h := range codeHeaderRows(o) {
		fmt.Fprintf(&b, "    .addHeader(%s, %s)\n", strconv.Quote(h.Key), strconv.Quote(h.Value))
	}
	b.WriteString("    .build();\n\nResponse response = client.newCall(request).execute();\n")
	b.WriteString("System.out.println(response.body().string());\n")
	return b.String()
}

func csMethod(method string) string {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case "GET":
		return "HttpMethod.Get"
	case "POST":
		return "HttpMethod.Post"
	case "PUT":
		return "HttpMethod.Put"
	case "DELETE":
		return "HttpMethod.Delete"
	case "PATCH":
		return "HttpMethod.Patch"
	case "HEAD":
		return "HttpMethod.Head"
	case "OPTIONS":
		return "HttpMethod.Options"
	case "TRACE":
		return "HttpMethod.Trace"
	}
	return "new HttpMethod(" + strconv.Quote(strings.ToUpper(strings.TrimSpace(method))) + ")"
}

func csharpCode(o *outgoing) string {
	var b strings.Builder
	b.WriteString("using System;\nusing System.Collections.Generic;\nusing System.IO;\nusing System.Net.Http;\nusing System.Text;\n\n")
	b.WriteString("var client = new HttpClient();\n")
	fmt.Fprintf(&b, "var request = new HttpRequestMessage(%s, %s);\n", csMethod(o.Method), strconv.Quote(finalURL(o)))
	for _, h := range codeHeaderRows(o) {
		fmt.Fprintf(&b, "request.Headers.TryAddWithoutValidation(%s, %s);\n", strconv.Quote(h.Key), strconv.Quote(h.Value))
	}
	contentType := codeContentType(o)
	switch o.BodyType {
	case "form-data":
		b.WriteString("var content = new MultipartFormDataContent();\n")
		for _, f := range o.FormFields {
			if f.Disabled || f.Key == "" {
				continue
			}
			if f.IsFile {
				fmt.Fprintf(&b, "content.Add(new ByteArrayContent(File.ReadAllBytes(%s)), %s, %s);\n",
					strconv.Quote(f.FilePath), strconv.Quote(f.Key), strconv.Quote(baseName(f.FilePath)))
			} else {
				fmt.Fprintf(&b, "content.Add(new StringContent(%s), %s);\n", strconv.Quote(f.Value), strconv.Quote(f.Key))
			}
		}
		b.WriteString("request.Content = content;\n")
	case "form":
		fields := parseBulkLines(o.Body)
		b.WriteString("request.Content = new FormUrlEncodedContent(new Dictionary<string, string>\n{\n")
		for _, f := range fields {
			fmt.Fprintf(&b, "    [%s] = %s,\n", strconv.Quote(f.Key), strconv.Quote(f.Value))
		}
		b.WriteString("});\n")
	case "json", "text":
		if o.Body != "" {
			fmt.Fprintf(&b, "request.Content = new StringContent(%s, Encoding.UTF8, %s);\n",
				strconv.Quote(o.Body), strconv.Quote(contentType))
		}
	}
	b.WriteString("\nvar response = await client.SendAsync(request);\n")
	b.WriteString("Console.WriteLine(await response.Content.ReadAsStringAsync());\n")
	return b.String()
}

func phpCode(o *outgoing) string {
	var b strings.Builder
	b.WriteString("<?php\n$ch = curl_init();\n")
	var headers []string
	for _, h := range codeHeaderRows(o) {
		headers = append(headers, phpQuote(h.Key+": "+h.Value))
	}
	if ct := codeContentType(o); ct != "" && o.BodyType != "form" && o.BodyType != "form-data" {
		headers = append(headers, phpQuote("Content-Type: "+ct))
	}
	var bodyLine string
	switch o.BodyType {
	case "form-data":
		var fields []string
		for _, f := range o.FormFields {
			if f.Disabled || f.Key == "" {
				continue
			}
			if f.IsFile {
				fields = append(fields, fmt.Sprintf("%s => new CURLFile(%s)", phpQuote(f.Key), phpQuote(f.FilePath)))
			} else {
				fields = append(fields, fmt.Sprintf("%s => %s", phpQuote(f.Key), phpQuote(f.Value)))
			}
		}
		if len(fields) > 0 {
			bodyLine = "$options[CURLOPT_POSTFIELDS] = [\n    " + strings.Join(fields, ",\n    ") + ",\n];\n"
		}
	case "form":
		var fields []string
		for _, f := range parseBulkLines(o.Body) {
			fields = append(fields, fmt.Sprintf("%s => %s", phpQuote(f.Key), phpQuote(f.Value)))
		}
		if len(fields) > 0 {
			bodyLine = "$options[CURLOPT_POSTFIELDS] = http_build_query([\n    " + strings.Join(fields, ",\n    ") + ",\n]);\n"
		}
	case "json", "text":
		if o.Body != "" {
			bodyLine = fmt.Sprintf("$options[CURLOPT_POSTFIELDS] = %s;\n", phpQuote(o.Body))
		}
	}
	fmt.Fprintf(&b, "$options = [\n    CURLOPT_URL => %s,\n    CURLOPT_CUSTOMREQUEST => %s,\n    CURLOPT_RETURNTRANSFER => true,\n    CURLOPT_FOLLOWLOCATION => %t,\n];\n",
		phpQuote(finalURL(o)), phpQuote(strings.ToUpper(o.Method)), o.FollowRedirects)
	if len(headers) > 0 {
		b.WriteString("$options[CURLOPT_HTTPHEADER] = [\n    " + strings.Join(headers, ",\n    ") + ",\n];\n")
	}
	b.WriteString(bodyLine)
	b.WriteString("curl_setopt_array($ch, $options);\n$response = curl_exec($ch);\n")
	b.WriteString("if ($response === false) {\n    echo curl_error($ch);\n} else {\n    echo $response;\n}\ncurl_close($ch);\n")
	return b.String()
}

func powershellCode(o *outgoing) string {
	var b strings.Builder
	b.WriteString("$headers = @{\n")
	for _, h := range codeHeaderRows(o) {
		fmt.Fprintf(&b, "    %s = %s\n", psQuote(h.Key), psQuote(h.Value))
	}
	b.WriteString("}\n\n")
	ct := codeContentType(o)
	switch o.BodyType {
	case "form-data":
		b.WriteString("$form = @{\n")
		for _, f := range o.FormFields {
			if f.Disabled || f.Key == "" {
				continue
			}
			if f.IsFile {
				fmt.Fprintf(&b, "    %s = Get-Item %s\n", psQuote(f.Key), psQuote(f.FilePath))
			} else {
				fmt.Fprintf(&b, "    %s = %s\n", psQuote(f.Key), psQuote(f.Value))
			}
		}
		b.WriteString("}\n")
		fmt.Fprintf(&b, "$response = Invoke-WebRequest -Method %s -Uri %s -Headers $headers -Form $form\n",
			psQuote(strings.ToUpper(o.Method)), psQuote(finalURL(o)))
	case "form":
		b.WriteString("$body = @{\n")
		for _, f := range parseBulkLines(o.Body) {
			fmt.Fprintf(&b, "    %s = %s\n", psQuote(f.Key), psQuote(f.Value))
		}
		b.WriteString("}\n")
		fmt.Fprintf(&b, "$response = Invoke-WebRequest -Method %s -Uri %s -Headers $headers -Body $body\n",
			psQuote(strings.ToUpper(o.Method)), psQuote(finalURL(o)))
	default:
		if o.Body != "" {
			fmt.Fprintf(&b, "$body = %s\n", psQuote(o.Body))
		}
		fmt.Fprintf(&b, "$response = Invoke-WebRequest -Method %s -Uri %s -Headers $headers",
			psQuote(strings.ToUpper(o.Method)), psQuote(finalURL(o)))
		if o.Body != "" {
			b.WriteString(" -Body $body")
		}
		if ct != "" {
			fmt.Fprintf(&b, " -ContentType %s", psQuote(ct))
		}
		b.WriteString("\n")
	}
	b.WriteString("$response.Content\n")
	return b.String()
}

func httpieCode(o *outgoing, follow bool) string {
	var b strings.Builder
	b.WriteString("http")
	if follow {
		b.WriteString(" --follow")
	}
	switch o.BodyType {
	case "form":
		b.WriteString(" --form")
	case "form-data":
		b.WriteString(" --multipart")
	}
	fmt.Fprintf(&b, " %s %s", strings.ToUpper(o.Method), shellQuote(finalURL(o)))
	for _, h := range codeHeaderRows(o) {
		fmt.Fprintf(&b, " \\\n  %s", shellQuote(h.Key+": "+h.Value))
	}
	switch o.BodyType {
	case "form":
		for _, f := range parseBulkLines(o.Body) {
			fmt.Fprintf(&b, " \\\n  %s", shellQuote(f.Key+"="+f.Value))
		}
	case "form-data":
		for _, f := range o.FormFields {
			if f.Disabled || f.Key == "" {
				continue
			}
			if f.IsFile {
				fmt.Fprintf(&b, " \\\n  %s", shellQuote(f.Key+"@"+f.FilePath))
			} else {
				fmt.Fprintf(&b, " \\\n  %s", shellQuote(f.Key+"="+f.Value))
			}
		}
	case "json", "text":
		if o.Body != "" {
			if ct := codeContentType(o); ct != "" {
				fmt.Fprintf(&b, " \\\n  %s", shellQuote("Content-Type: "+ct))
			}
			fmt.Fprintf(&b, " \\\n  --raw %s", shellQuote(o.Body))
		}
	}
	b.WriteString("\n")
	return b.String()
}
