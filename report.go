package main

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"
)

// xmlEscape escapes one text run for XML attribute or element content.
func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// runReportJUnit renders a run as JUnit XML, the format CI dashboards read: a
// testcase per step, <failure> for assertion/5xx failures, <error> for
// transport errors.
func runReportJUnit(rs []runResult, now time.Time) string {
	st := runStatsOf(rs)
	errorsN := 0
	for _, r := range rs {
		if !r.ok {
			errorsN++
		}
	}
	failuresN := st.fail - errorsN
	if failuresN < 0 {
		failuresN = 0
	}
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n")
	b.WriteString(fmt.Sprintf("<testsuite name=\"ApiTool 集合运行\" tests=\"%d\" failures=\"%d\" errors=\"%d\" skipped=\"0\" time=\"%.3f\" timestamp=\"%s\">\n",
		len(rs), failuresN, errorsN, st.total.Seconds(), xmlEscape(now.Format(time.RFC3339))))
	for _, r := range rs {
		b.WriteString(fmt.Sprintf("  <testcase classname=\"集合运行\" name=\"%s\" time=\"%.3f\"",
			xmlEscape(stepLabel(r)), r.elapsed.Seconds()))
		switch {
		case !r.ok:
			b.WriteString(">\n")
			msg := "请求错误"
			if r.err != "" {
				msg = r.err
			}
			b.WriteString(fmt.Sprintf("    <error message=\"%s\">%s</error>\n", xmlEscape(snippet(msg, 240)), xmlEscape(reportDetail(r))))
			b.WriteString("  </testcase>\n")
		case r.failed():
			b.WriteString(">\n")
			msg := "HTTP " + strconv.Itoa(r.status)
			if r.assertFailed > 0 {
				msg = fmt.Sprintf("断言失败 %d 条", r.assertFailed)
			}
			b.WriteString(fmt.Sprintf("    <failure message=\"%s\">%s</failure>\n", xmlEscape(msg), xmlEscape(reportDetail(r))))
			b.WriteString("  </testcase>\n")
		default:
			b.WriteString("/>\n")
		}
	}
	b.WriteString("</testsuite>\n")
	return b.String()
}

// reportDetail is a failed step's assertion details and response excerpt, the
// text a JUnit/HTML report shows under the failure.
func reportDetail(r runResult) string {
	var parts []string
	if r.assertDetail != "" {
		parts = append(parts, "断言："+r.assertDetail)
	}
	if r.bodyExcerpt != "" {
		parts = append(parts, "响应："+r.bodyExcerpt)
	}
	if r.err != "" {
		parts = append(parts, "错误："+r.err)
	}
	if len(parts) == 0 {
		parts = append(parts, "状态码 "+strconv.Itoa(r.status))
	}
	return strings.Join(parts, "\n")
}

// runReportHTML renders a run as a standalone page: summary, one row per step,
// and a details section for every failed step.
func runReportHTML(rs []runResult, now time.Time) string {
	st := runStatsOf(rs)
	ok := st.fail == 0
	accent, verdict := "#15803d", "全部通过"
	if !ok {
		accent, verdict = "#b91c1c", fmt.Sprintf("失败 %d", st.fail)
	}
	e := html.EscapeString
	var b strings.Builder
	b.WriteString("<!doctype html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\">")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">")
	b.WriteString("<title>集合运行报告</title><style>")
	b.WriteString("body{font-family:system-ui,-apple-system,'Segoe UI',sans-serif;margin:0;padding:32px;color:#111827;background:#f9fafb}")
	b.WriteString("main{max-width:960px;margin:0 auto}h1{font-size:22px;margin:0 0 6px}.sub{color:#6b7280;font-size:13px;margin-bottom:20px}")
	b.WriteString(".card{background:#fff;border:1px solid #e5e7eb;border-radius:10px;padding:18px 20px;margin-bottom:18px}")
	b.WriteString("table{width:100%;border-collapse:collapse;font-size:13px}th,td{text-align:left;padding:8px 10px;border-bottom:1px solid #f3f4f6}th{color:#6b7280;font-weight:600;font-size:12px}")
	b.WriteString(".pass{color:#15803d;font-weight:600}.fail{color:#b91c1c;font-weight:600}.muted{color:#9ca3af}")
	b.WriteString("pre{white-space:pre-wrap;word-break:break-word;background:#f9fafb;border:1px solid #f3f4f6;border-radius:8px;padding:10px;font-size:12px;margin:6px 0 14px}")
	b.WriteString(".verdict{font-size:18px;font-weight:700;color:" + accent + "}")
	b.WriteString("</style></head><body><main>")
	b.WriteString("<h1>集合运行报告</h1><div class=\"sub\">" + e(now.Format("2006-01-02 15:04:05")) + "</div>")
	b.WriteString("<div class=\"card\"><div class=\"verdict\">" + e(verdict) + "</div><div class=\"sub\" style=\"margin:6px 0 0\">")
	b.WriteString(fmt.Sprintf("通过 %d · 失败 %d · 断言失败 %d · 共 %d 步 · 总耗时 %s",
		st.pass, st.fail, st.assertFailed, len(rs), st.total.Round(time.Millisecond)))
	b.WriteString("</div></div>")
	b.WriteString("<div class=\"card\"><table><thead><tr><th>步骤</th><th>状态</th><th>断言</th><th>耗时</th></tr></thead><tbody>")
	for _, r := range rs {
		cls, status := "pass", strconv.Itoa(r.status)
		if r.failed() {
			cls = "fail"
		}
		if r.err != "" {
			status = "错误"
		}
		assert := "—"
		if r.assertTotal > 0 {
			assert = fmt.Sprintf("%d/%d 通过", r.assertTotal-r.assertFailed, r.assertTotal)
		}
		b.WriteString("<tr><td>" + e(stepLabel(r)) + "</td><td class=\"" + cls + "\">" + e(status) +
			"</td><td>" + e(assert) + "</td><td class=\"muted\">" + e(r.elapsed.Round(time.Millisecond).String()) + "</td></tr>")
	}
	b.WriteString("</tbody></table></div>")
	details := false
	for _, r := range rs {
		if !r.failed() {
			continue
		}
		if !details {
			details = true
			b.WriteString("<div class=\"card\"><h1 style=\"font-size:15px;margin-bottom:10px\">失败详情</h1>")
		}
		b.WriteString("<div style=\"font-size:13px;font-weight:600;margin-top:8px\">" + e(stepLabel(r)) + "</div>")
		b.WriteString("<pre>" + e(reportDetail(r)) + "</pre>")
	}
	if details {
		b.WriteString("</div>")
	}
	b.WriteString("</main></body></html>\n")
	return b.String()
}
