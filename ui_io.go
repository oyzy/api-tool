package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// applyCurlImport fills the editor from a parsed cURL command; a save then
// stores it like any new request.
func (m *model) applyCurlImport(req curlRequest) {
	m.newRequest()
	m.t().method = req.method
	m.t().url = req.url
	m.t().params = append([]kv(nil), req.params...)
	m.t().headers = append([]kv(nil), req.headers...)
	m.t().body = req.body
	m.t().bodyType = req.bodyType
	if m.t().bodyType == "" {
		m.t().bodyType = "none"
	}
	m.t().formFields = append([]formField(nil), req.formFields...)
	m.t().followRedirects = req.followRedirects
	m.t().checkBodyJSON()
}

// collectionExport is the portable JSON document of a collection backup: the
// folders (as paths) and the saved requests.
type collectionExport struct {
	Version     int                   `json:"version"`
	App         string                `json:"app"`
	Groups      []string              `json:"groups"`
	GroupAuth   map[string]authConfig `json:"groupAuth,omitempty"`
	Collections []savedRequest        `json:"collections"`
}

// exportCollectionsJSON builds the portable document for the folders and the
// saved requests.
func (m *model) exportCollectionsJSON() []byte {
	doc := collectionExport{
		Version:     1,
		App:         "apitool",
		Groups:      m.groupNames(),
		GroupAuth:   m.groupAuth,
		Collections: append([]savedRequest(nil), m.collections...),
	}
	b, _ := json.MarshalIndent(doc, "", "  ")
	return b
}

// importCollectionsJSON merges an exported document: folders that do not exist
// yet are appended, every request is added, and the counts are returned.
func (m *model) importCollectionsJSON(data []byte) (int, int, int, error) {
	var doc collectionExport
	if err := json.Unmarshal(data, &doc); err != nil {
		return 0, 0, 0, err
	}
	// a foreign JSON (a Postman export, anything) unmarshals vacuously into
	// the export shape: require our own markers before accepting it
	if doc.Version == 0 && doc.App == "" && len(doc.Collections) == 0 && len(doc.Groups) == 0 {
		return 0, 0, 0, errors.New("不是有效的集合备份")
	}
	newGroups, added, updated := 0, 0, 0
	existing := map[string]bool{}
	for _, g := range m.groupNames() {
		existing[g] = true
	}
	for _, g := range doc.Groups {
		if g != "" && !existing[g] {
			existing[g] = true
			m.groups = append(m.groups, g)
			newGroups++
		}
	}
	for _, g := range sortedKeys(doc.GroupAuth) {
		if !existing[g] {
			existing[g] = true
			m.groups = append(m.groups, g)
			newGroups++
		}
		m.setGroupAuth(g, doc.GroupAuth[g])
	}
	for _, s := range doc.Collections {
		if s.Group != "" && !existing[s.Group] {
			existing[s.Group] = true
			m.groups = append(m.groups, s.Group)
			newGroups++
		}
		match := matchCollection(s)
		replaced := false
		for i := range m.collections {
			if match(m.collections[i]) {
				id := m.collections[i].ID
				m.collections[i] = s
				m.collections[i].ID = id
				replaced = true
				break
			}
		}
		if replaced {
			updated++
		} else {
			m.collections = append(m.collections, s)
			added++
		}
	}
	m.rebuildCollRows()
	m.persist()
	return newGroups, added, updated, nil
}

// importCollectionsDialog offers the file picker for a collection backup.
// onFileDrop routes files dragged onto the window: collection and Postman JSON
// imports itself, a CSV preloads the data-driven run, anything else gets a
// hint. The driver dispatches drop events on the window thread. The result
// carries Repaint — without it the painter skips the frame and the toast the
// drop scheduled never renders.
func (m *model) onFileDrop(ev gfx.FileDropEvent) gfx.EventResult {
	if ev.Phase != gfx.FileDropDrop {
		return gfx.EventResult{}
	}
	for _, path := range ev.Paths {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".json", ".har", ".yaml", ".yml":
			data, err := os.ReadFile(path)
			if err != nil {
				m.toaster.Show("读取失败", err.Error(), ui.ToastError)
				continue
			}
			fallback := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
			// whichever shape parses first wins: OpenAPI/Swagger, HAR and
			// Postman exports are recognized by their shape, our backup
			// requires its own markers
			if _, oerr := parseOpenAPIFile(data, fallback); oerr == nil {
				m.importOpenAPIFiles([]string{path})
				continue
			}
			if _, herr := parseHARFile(data, fallback); herr == nil {
				m.importHARFiles([]string{path})
				continue
			}
			if _, perr := parsePostmanFile(data, filepath.Base(path)); perr == nil {
				m.importPostmanFiles([]string{path})
				continue
			}
			if _, _, _, jerr := m.importCollectionsJSON(data); jerr == nil {
				m.importCollectionsFromFile(path)
				continue
			}
			m.toaster.Show("无法导入", filepath.Base(path)+" 不是 OpenAPI、HAR、Postman 或集合备份", ui.ToastError)
		case ".csv":
			data, err := os.ReadFile(path)
			if err != nil {
				m.toaster.Show("读取失败", err.Error(), ui.ToastError)
				continue
			}
			cols, rows, err := parseCSV(data)
			if err != nil || len(rows) == 0 {
				m.toaster.Show("CSV 解析失败", "除表头外没有数据行", ui.ToastError)
				continue
			}
			m.dataRunFile, m.dataRunCols, m.dataRunRows = filepath.Base(path), cols, rows
			m.toaster.Show("CSV 已就绪", fmt.Sprintf("%s：%d 行 × %d 列，右键接口选「数据驱动运行…」即可使用", m.dataRunFile, len(rows), len(cols)), ui.ToastSuccess)
		default:
			m.toaster.Show("暂不支持", filepath.Base(path)+"：拖入 .json / .har / .yaml（集合、Postman、OpenAPI、HAR）或 .csv（数据驱动）", ui.ToastInfo)
		}
	}
	return gfx.EventResult{Handled: true, Repaint: true}
}

func (m *model) importCollectionsDialog() {
	files, err := app.OpenFiles(app.OpenFileOptions{
		Title:   "导入集合",
		Filters: []app.FileFilter{{Name: "JSON", Pattern: "*.json"}},
	})
	if err != nil {
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		m.toaster.Show("导入失败", err.Error(), ui.ToastError)
		return
	}
	if len(files) == 0 {
		return
	}
	m.importCollectionsFromFile(files[0])
}

// importPostmanFiles absorbs Postman exports: collections become collection
// entries with their folder tree, environment exports become env sets (same
// name = overwritten), and the result lands in the store.
func (m *model) importPostmanFiles(paths []string) {
	var res importResult
	imported := 0
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			m.toaster.Show("读取失败", path, ui.ToastError)
			continue
		}
		part, err := parsePostmanFile(data, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
		if err != nil {
			m.toaster.Show("导入失败", path+": "+err.Error(), ui.ToastError)
			continue
		}
		res.absorb(part)
		imported++
	}
	if imported == 0 {
		return
	}
	added, updated := m.importParsedResult(res)
	m.toaster.Show("导入完成", fmt.Sprintf("%d 个文件：新增 %d、更新 %d、环境 %d", imported, added, updated, len(res.envSets)), ui.ToastSuccess)
}

// importParsedResult merges a parsed Postman export into the store: a group
// that does not exist is added, an entry with the same name/folder/method/URL
// updates the one that is there (a re-import never duplicates), and an env
// set with the same name is overwritten.
// matchCollection finds the collection entry a re-import updates: the same
// name, folder, method and URL is the same interface, however many times its
// export lands here.
func matchCollection(s savedRequest) func(savedRequest) bool {
	return func(e savedRequest) bool {
		return e.Name == s.Name && e.Group == s.Group && e.Method == s.Method && e.URL == s.URL
	}
}

func (m *model) importParsedResult(res importResult) (added, updated int) {
	for _, g := range res.groups {
		if !containsString(m.groups, g) {
			m.groups = append(m.groups, g)
		}
	}
	for g, a := range res.groupAuth {
		if !containsString(m.groups, g) {
			m.groups = append(m.groups, g)
		}
		m.setGroupAuth(g, a)
	}
	for _, s := range res.collections {
		match := matchCollection(s)
		replaced := false
		for i := range m.collections {
			if match(m.collections[i]) {
				id := m.collections[i].ID // the entry keeps its identity
				m.collections[i] = s
				m.collections[i].ID = id
				replaced = true
				break
			}
		}
		if replaced {
			updated++
		} else {
			m.collections = append(m.collections, s)
			added++
		}
	}
	for _, es := range res.envSets {
		if idx := m.envIndex(es.Name); idx >= 0 {
			m.envSets[idx].Vars = es.Vars
		} else {
			m.envSets = append(m.envSets, es)
		}
	}
	m.rebuildCollRows()
	m.persist()
	return added, updated
}

// importHARFiles absorbs browser/proxy HAR captures through the same merge
// path as Postman exports: same name/folder/method/URL updates in place.
func (m *model) importHARFiles(paths []string) {
	var res importResult
	imported := 0
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			m.toaster.Show("读取失败", path, ui.ToastError)
			continue
		}
		fallback := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		part, err := parseHARFile(data, fallback)
		if err != nil {
			m.toaster.Show("导入失败", path+": "+err.Error(), ui.ToastError)
			continue
		}
		res.absorb(part)
		imported++
	}
	if imported == 0 {
		return
	}
	added, updated := m.importParsedResult(res)
	m.toaster.Show("HAR 导入完成", fmt.Sprintf("%d 个文件：新增 %d、更新 %d", imported, added, updated), ui.ToastSuccess)
}

// importOpenAPIFiles absorbs OpenAPI/Swagger documents (JSON or YAML) through
// the same merge path.
func (m *model) importOpenAPIFiles(paths []string) {
	var res importResult
	imported := 0
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			m.toaster.Show("读取失败", path, ui.ToastError)
			continue
		}
		fallback := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		part, err := parseOpenAPIFile(data, fallback)
		if err != nil {
			m.toaster.Show("导入失败", path+": "+err.Error(), ui.ToastError)
			continue
		}
		res.absorb(part)
		imported++
	}
	if imported == 0 {
		return
	}
	added, updated := m.importParsedResult(res)
	m.toaster.Show("OpenAPI 导入完成", fmt.Sprintf("%d 个文件：新增 %d、更新 %d", imported, added, updated), ui.ToastSuccess)
}

// importHARDialog picks HAR captures.
func (m *model) importHARDialog() {
	files, err := app.OpenFiles(app.OpenFileOptions{
		Title:   "选择 HAR 抓包文件",
		Filters: []app.FileFilter{{Name: "HAR", Pattern: "*.har;*.json"}},
	})
	if err != nil {
		if !errors.Is(err, app.ErrCanceled) {
			m.toaster.Show("打开失败", err.Error(), ui.ToastError)
		}
		return
	}
	if len(files) > 0 {
		m.importHARFiles(files)
	}
}

// importOpenAPIDialog picks OpenAPI/Swagger documents in JSON or YAML.
func (m *model) importOpenAPIDialog() {
	files, err := app.OpenFiles(app.OpenFileOptions{
		Title:   "选择 OpenAPI / Swagger 文件",
		Filters: []app.FileFilter{{Name: "OpenAPI", Pattern: "*.json;*.yaml;*.yml"}},
	})
	if err != nil {
		if !errors.Is(err, app.ErrCanceled) {
			m.toaster.Show("打开失败", err.Error(), ui.ToastError)
		}
		return
	}
	if len(files) > 0 {
		m.importOpenAPIFiles(files)
	}
}

// importPostmanDialog picks Postman exports (collections or environments)
// and hands them to the importer.
func (m *model) importPostmanDialog() {
	files, err := app.OpenFiles(app.OpenFileOptions{Title: "选择 Postman 导出文件"})
	if err != nil {
		if !errors.Is(err, app.ErrCanceled) {
			m.toaster.Show("打开失败", err.Error(), ui.ToastError)
		}
		return
	}
	if len(files) > 0 {
		m.importPostmanFiles(files)
	}
}

// importCollectionsFromFile reads a collection backup and merges it.
func (m *model) importCollectionsFromFile(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		m.toaster.Show("导入失败", err.Error(), ui.ToastError)
		return
	}
	newGroups, added, updated, err := m.importCollectionsJSON(data)
	if err != nil {
		m.toaster.Show("导入失败", "文件不是有效的集合备份", ui.ToastError)
		return
	}
	m.toaster.Show("已导入", fmt.Sprintf("新增 %d · 更新 %d · 分组 %d", added, updated, newGroups), ui.ToastSuccess)
}

// saveRunReport offers a save picker and writes the finished run as JUnit XML
// or a standalone HTML page.
func (m *model) saveRunReport(kind string) {
	now := time.Now()
	name, ext, body := "run-report.xml", ".xml", runReportJUnit(m.runResults, now)
	title := "导出 JUnit 报告"
	if kind == "html" {
		name, ext, body = "run-report.html", ".html", runReportHTML(m.runResults, now)
		title = "导出 HTML 报告"
	}
	path, err := app.SaveFile(app.SaveFileOptions{
		Title:            title,
		SuggestedName:    name,
		DefaultExtension: ext,
	})
	if err != nil {
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		m.toaster.Show("导出失败", err.Error(), ui.ToastError)
		return
	}
	if path == "" {
		return
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		m.toaster.Show("导出失败", err.Error(), ui.ToastError)
		return
	}
	m.toaster.Show("报告已导出", path, ui.ToastSuccess)
}

// exportPostmanToFile offers a save picker and writes the workspace as a
// Postman Collection v2.1 document.
func (m *model) exportPostmanToFile() {
	body := m.exportPostmanJSON()
	if body == nil {
		m.toaster.Show("导出失败", "无法生成 Postman 集合 JSON", ui.ToastError)
		return
	}
	path, err := app.SaveFile(app.SaveFileOptions{
		Title:            "导出 Postman 集合",
		SuggestedName:    "apitool-postman-collection.json",
		DefaultExtension: ".json",
	})
	if err != nil {
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		m.toaster.Show("导出失败", err.Error(), ui.ToastError)
		return
	}
	if path == "" {
		return
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		m.toaster.Show("导出失败", err.Error(), ui.ToastError)
		return
	}
	m.toaster.Show("已导出", "Postman 集合已写入 "+path, ui.ToastSuccess)
}

// exportCollectionsToFile offers a save picker and writes the document there.
func (m *model) exportCollectionsToFile() {
	path, err := app.SaveFile(app.SaveFileOptions{
		Title:            "导出集合",
		SuggestedName:    "apitool-collections.json",
		DefaultExtension: ".json",
	})
	if err != nil {
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		m.toaster.Show("导出失败", err.Error(), ui.ToastError)
		return
	}
	if path == "" {
		return
	}
	if err := os.WriteFile(path, m.exportCollectionsJSON(), 0o644); err != nil {
		m.toaster.Show("导出失败", err.Error(), ui.ToastError)
		return
	}
	m.toaster.Show("已导出", path, ui.ToastSuccess)
}
