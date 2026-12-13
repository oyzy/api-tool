package main

import (
	"strconv"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

// collRow is one visible row of the collection tree: a group header or a
// saved request in one.
type collRow struct {
	group  bool
	name   string // the group's, or the request's
	method string // a request row's
	coll   int    // the request's index in m.collections
	count  int    // a group row's member count
}

// collectionList declares the saved requests as a tree: one collapsible row
// per group, its requests under it, with a search field over them.
func (m *model) collectionList(c ui.C, theme *ui.Theme) {
	if m.collQuery != m.collQuerySeen {
		m.collQuerySeen = m.collQuery
		m.rebuildCollRows()
	}
	// the search and the toolbar come FIRST: a fresh install (nothing saved
	// yet) still needs its import and new-group entries visible
	ui.TextField(c, &m.collQuery, "搜索", "搜索接口名").Icon(icoSearch).PadX(10)
	if len(m.collections) == 0 && len(m.groups) == 0 {
		ui.Row(c).Gap(8).PadX(10).Children(func() {
			importBtn := ui.Button(c, "导入集合").Small().Ghost().Icon(icoDownload).IconOnly().Tooltip("导入 cURL 命令、集合或 Postman 文件")
			if importBtn.Clicked() {
				m.importMenuOpen = true
			}
			m.importMenu(c, importBtn)
			if ui.Button(c, "新建分组").Small().Ghost().Icon(icoPlus).IconOnly().Tooltip("新建分组").Clicked() {
				m.openNewGroupDialog("")
			}
		})
		emptyState(c, theme, icoFolder, "暂无收藏", "保存一个请求后，它会出现在这里")
		return
	}
	// no Grow: in a Column it would stretch the field down the sidebar
	ui.Row(c).Gap(8).PadX(10).Children(func() {
		// Icon-only: labelled buttons overflow the 240px sidebar; the tooltips
		// carry the names.
		importBtn := ui.Button(c, "导入集合").Small().Ghost().Icon(icoDownload).IconOnly().Tooltip("导入 cURL 命令、集合或 Postman 文件")
		if importBtn.Clicked() {
			m.importMenuOpen = true
		}
		m.importMenu(c, importBtn)
		exportBtn := ui.Button(c, "导出集合").Small().Ghost().Icon(icoUpload).IconOnly().Tooltip("导出集合")
		if exportBtn.Clicked() {
			m.exportMenuOpen = true
		}
		ui.Menu(c, exportBtn, &m.exportMenuOpen, func(menu *ui.MenuItems) {
			if menu.Item("ApiTool 集合 JSON…").Clicked() {
				m.c.After(func() { m.exportCollectionsToFile() })
			}
			if menu.Item("Postman 集合 v2.1…").Clicked() {
				m.c.After(func() { m.exportPostmanToFile() })
			}
			if menu.Item("OpenAPI 3（JSON）…").Clicked() {
				m.c.After(func() { m.exportOpenAPIToFile(false) })
			}
			if menu.Item("OpenAPI 3（YAML）…").Clicked() {
				m.c.After(func() { m.exportOpenAPIToFile(true) })
			}
			if menu.Item("HAR 抓包…").Clicked() {
				m.c.After(func() { m.exportHARToFile() })
			}
		})
		if ui.Button(c, "新建分组").Small().Ghost().Icon(icoPlus).IconOnly().Tooltip("新建分组").Clicked() {
			m.openNewGroupDialog("")
		}
		ui.Spacer(c)
		if ui.Button(c, "运行全部").Small().Outline().Icon(icoPlay).IconOnly().Tooltip("运行全部分组").Clicked() {
			m.startRun(allIndices(len(m.collections)))
		}
	})
	ui.Tree(c, &m.collTree, len(m.collRows), m.collLabelFn, m.collContentFn).Grow(1)
	if i, ok := m.collTree.Toggled(); ok {
		c.After(func() { m.toggleCollRow(i) })
	}
	if i, ok := m.collTree.Chosen(); ok {
		c.After(func() { m.chooseCollRow(i) })
	}
	if mv, ok := m.collTree.Dropped(); ok {
		c.After(func() { m.dropCollRow(mv) })
	}
}

// groupNames lists every folder path in order, plus any a legacy file only
// references through its members. A path carries its nesting: 用户服务/管理端
// is 管理端 inside 用户服务.
func (m *model) groupNames() []string {
	names := append([]string(nil), m.groups...)
	seen := map[string]bool{}
	for _, g := range m.groups {
		seen[g] = true
	}
	for _, s := range m.collections {
		if s.Group != "" && !seen[s.Group] {
			seen[s.Group] = true
			names = append(names, s.Group)
		}
	}
	return names
}

// parentOf is the path of the folder a path sits in, "" for the root level.
func parentOf(path string) string {
	if i := strings.LastIndex(path, "/"); i > 0 {
		return path[:i]
	}
	return ""
}

// joinPath is a folder's path under parent.
func joinPath(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + "/" + name
}

// rebuildCollRows flattens the folder tree: each folder row is followed by its
// subfolders and its requests (the way Postman nests collections), and the
// requests without a folder sit at the root.
func (m *model) rebuildCollRows() {
	// Searching flattens the tree: every request whose name matches, no folders.
	if q := strings.ToLower(strings.TrimSpace(m.collQuery)); q != "" {
		var rows []collRow
		for i, s := range m.collections {
			if strings.Contains(strings.ToLower(s.Name), q) {
				rows = append(rows, collRow{name: s.Name, method: s.Method, coll: i})
			}
		}
		m.collRows = rows
		return
	}
	// the subfolders of each parent, in the folders' own order
	children := map[string][]string{}
	for _, g := range m.groupNames() {
		children[parentOf(g)] = append(children[parentOf(g)], g)
	}
	rows := make([]collRow, 0, len(m.collections)+len(m.groups))
	var walk func(parent string, depth int)
	walk = func(parent string, depth int) {
		// each level: its folders first, each walked with its own subtree,
		// then the requests that sit directly in this folder
		for _, g := range children[parent] {
			var members []int
			for i, s := range m.collections {
				if s.Group == g {
					members = append(members, i)
				}
			}
			rows = append(rows, collRow{group: true, name: g, count: len(members)})
			if !m.collapsed[g] {
				walk(g, depth+1)
			}
		}
		for i, s := range m.collections {
			if s.Group == parent {
				rows = append(rows, collRow{name: s.Name, method: s.Method, coll: i})
			}
		}
	}
	walk("", 0)
	m.collRows = rows
}

// groupDepth is how deep a folder path nests: 用户服务 is 0, 用户服务/管理端 is 1.
func groupDepth(path string) int { return strings.Count(path, "/") }

func (m *model) collNodeAt(i int) ui.TreeNode {
	if i < 0 || i >= len(m.collRows) {
		return ui.TreeNode{}
	}
	r := &m.collRows[i]
	if r.group {
		return ui.TreeNode{Depth: groupDepth(r.name), Branch: true, Expanded: !m.collapsed[r.name]}
	}
	depth := 0
	if r.coll >= 0 && r.coll < len(m.collections) && m.collections[r.coll].Group != "" {
		// a request in a folder sits one level under it; a root request is 0
		depth = groupDepth(m.collections[r.coll].Group) + 1
	}
	return ui.TreeNode{Depth: depth}
}

func (m *model) collLabelAt(i int) string {
	if i < 0 || i >= len(m.collRows) {
		return ""
	}
	return m.collRows[i].name
}

// collRowContent paints a tree row: a folder glyph, a group's name and count,
// or a request's method and name. The name is a label of the row, so a click,
// the hover and a right click reach the row, and the context menu covers all
// of it.
func (m *model) collRowContent(i int) {
	if i < 0 || i >= len(m.collRows) {
		return
	}
	r := m.collRows[i]
	var label ui.Box
	// PadLeft keeps a root-level request's mark off the panel edge; rows under
	// a folder are already indented by the tree.
	ui.Row(m.c).PadLeft(4).Gap(8).Items(ui.Center).Children(func() {
		if r.group {
			ui.Icon(m.c, icoFolder)
			// a nested folder's path is its address; the tree shows the name
			label = ui.Text(m.c, baseName(r.name)).Grow(1).Ellipsis().LabelFor(m.collTree.RowID(i))
			ui.Text(m.c, strconv.Itoa(r.count)).Muted().FontSize(12)
		} else {
			ui.Text(m.c, r.method).Mono().FontSize(11).Color(methodColor(r.method)).Width(52)
			label = ui.Text(m.c, r.name).Grow(1).Ellipsis().LabelFor(m.collTree.RowID(i))
		}
	})
	if !label.Valid() {
		return
	}
	ui.ContextMenu(m.c, label, func(menu *ui.MenuItems) {
		if r.group {
			m.groupMenuItems(menu, r.name)
		} else {
			m.requestMenuItems(menu, r.coll)
		}
	})
}

// toggleCollRow folds or unfolds the group of visible row i.
func (m *model) toggleCollRow(i int) {
	if i < 0 || i >= len(m.collRows) || !m.collRows[i].group {
		return
	}
	m.toggleGroup(m.collRows[i].name)
}

func (m *model) toggleGroup(name string) {
	if m.collapsed[name] {
		delete(m.collapsed, name)
	} else {
		m.collapsed[name] = true
	}
	m.rebuildCollRows()
}

// chooseCollRow opens a request, or folds a group when one is clicked.
func (m *model) chooseCollRow(i int) {
	if i < 0 || i >= len(m.collRows) {
		return
	}
	r := m.collRows[i]
	if r.group {
		m.toggleGroup(r.name)
		return
	}
	m.loadCollection(r.coll)
}

// canDropColl says which drags the tree takes: a request becomes the sibling
// of another request or joins a folder (at any depth); a folder is reordered
// beside a folder of the same parent or nested into another one it is not
// already inside of.
func (m *model) canDropColl(from, to int, where ui.TreeDrop) bool {
	if from < 0 || from >= len(m.collRows) || to < 0 || to >= len(m.collRows) || from == to {
		return false
	}
	src, dst := m.collRows[from], m.collRows[to]
	switch {
	case !src.group && !dst.group:
		return where == ui.TreeDropBefore || where == ui.TreeDropAfter
	case !src.group && dst.group:
		return where == ui.TreeDropInside && m.collections[src.coll].Group != dst.name
	case src.group && dst.group && where == ui.TreeDropInside:
		// nesting a folder into itself or its own subtree would lose it
		return dst.name != src.name && !strings.HasPrefix(dst.name, src.name+"/")
	case src.group && dst.group:
		return parentOf(src.name) == parentOf(dst.name) &&
			(where == ui.TreeDropBefore || where == ui.TreeDropAfter)
	}
	return false // a folder never drops onto a request
}

// dropCollRow applies the drop the tree reports.
func (m *model) dropCollRow(mv ui.TreeMove) {
	if mv.From < 0 || mv.From >= len(m.collRows) || mv.To < 0 || mv.To >= len(m.collRows) {
		return
	}
	src, dst := m.collRows[mv.From], m.collRows[mv.To]
	switch {
	case !src.group && !dst.group:
		m.reorderCollTo(src.coll, dst.coll, mv.Where == ui.TreeDropBefore)
	case !src.group && dst.group && mv.Where == ui.TreeDropInside:
		m.moveCollTo(src.coll, dst.name)
	case src.group && dst.group && mv.Where == ui.TreeDropInside:
		m.moveFolderTo(src.name, dst.name)
	case src.group && dst.group:
		m.reorderGroupTo(src.name, dst.name, mv.Where == ui.TreeDropBefore)
	}
}

// moveFolderTo nests a folder (and everything inside it) under another one,
// rewriting the paths of the folder, its subfolders and its requests, and
// keeping the moved block together right after its new parent.
func (m *model) moveFolderTo(folder, parent string) {
	if parent == folder || strings.HasPrefix(parent, folder+"/") {
		return // nesting a folder into itself would lose it
	}
	newPath := joinPath(parent, baseName(folder))
	// collect the folder's block — itself and its subfolders, renamed — and
	// keep every other folder in its order
	var block, kept []string
	for _, g := range m.groups {
		if g == folder || strings.HasPrefix(g, folder+"/") {
			block = append(block, newPath+strings.TrimPrefix(g, folder))
			continue
		}
		kept = append(kept, g)
	}
	for i, s := range m.collections {
		if s.Group == folder || strings.HasPrefix(s.Group, folder+"/") {
			m.collections[i].Group = newPath + strings.TrimPrefix(s.Group, folder)
		}
	}
	m.remapGroupAuth(folder, newPath)
	// the block lands right after the new parent's own subtree
	at := len(kept)
	if p := m.groupIndex(parent); p >= 0 {
		at = p + 1
		for at < len(kept) && (kept[at] == parent || strings.HasPrefix(kept[at], parent+"/")) {
			at++
		}
		if at > len(kept) {
			at = len(kept)
		}
	}
	kept = append(kept[:at], append(block, kept[at:]...)...)
	m.groups = kept
	delete(m.collapsed, folder)
	m.rebuildCollRows()
	m.persist()
}

// reorderCollTo moves a request beside another one, taking its folder; the
// editor's entry index follows the move.
func (m *model) reorderCollTo(from, to int, before bool) {
	if from < 0 || from >= len(m.collections) || to < 0 || to >= len(m.collections) || from == to {
		return
	}
	s := m.collections[from]
	s.Group = m.collections[to].Group // the moved request joins the target's folder
	m.collections = append(m.collections[:from], m.collections[from+1:]...)
	t := to
	if to > from {
		t--
	}
	if !before {
		t++
	}
	m.collections = append(m.collections[:t], append([]savedRequest{s}, m.collections[t:]...)...)
	for k := range m.tabs { // every tab's entry index follows the shift
		e := m.tabs[k].editing
		if e == from {
			m.tabs[k].editing = t
		} else if from < e && e <= t {
			m.tabs[k].editing--
		} else if t <= e && e < from {
			m.tabs[k].editing++
		}
	}
	m.rebuildCollRows()
	m.persist()
}

// reorderGroupTo moves a folder beside another one of the same parent.
func (m *model) reorderGroupTo(fromName, toName string, before bool) {
	if parentOf(fromName) != parentOf(toName) {
		return
	}
	f, t := m.groupIndex(fromName), m.groupIndex(toName)
	if f < 0 || t < 0 || f == t {
		return
	}
	g := m.groups[f]
	m.groups = append(m.groups[:f], m.groups[f+1:]...)
	if t > f {
		t--
	}
	if !before {
		t++
	}
	m.groups = append(m.groups[:t], append([]string{g}, m.groups[t:]...)...)
	m.rebuildCollRows()
	m.persist()
}

// requestMenuItems is a saved request's context menu.
func (m *model) requestMenuItems(menu *ui.MenuItems, coll int) {
	if menu.Item("打开").Icon(icoFolder).Clicked() {
		m.c.After(func() { m.loadCollection(coll) })
	}
	if menu.Item("运行").Icon(icoPlay).Clicked() {
		m.c.After(func() { m.startRun([]int{coll}) })
	}
	if menu.Item("数据驱动运行…").Icon(icoFolder).Clicked() {
		m.c.After(func() { m.openDataRun([]int{coll}) })
	}
	if menu.Item("复制接口").Icon(icoCopy).Clicked() {
		m.c.After(func() { m.duplicateCollection(coll) })
	}
	// 复制为 copies the ROW's request, not the editor's content
	menu.Sub("复制为", func(to *ui.MenuItems) {
		for _, lang := range codeLangs {
			lang := lang
			if to.Item(langLabel(lang)).Clicked() {
				m.c.After(func() {
					code := generateCode(lang, m.toOutgoing(m.collections[coll], m.t().followRedirects, m.activeEnvs()), m.t().followRedirects)
					if err := app.SetClipboardText(code); err != nil {
						m.toaster.Show("复制失败", err.Error(), ui.ToastError)
						return
					}
					m.toaster.Show("已复制", langLabel(lang)+" 已复制到剪贴板", ui.ToastSuccess)
				})
			}
		}
	})
	if menu.Item("重命名").Icon(icoPencil).Clicked() {
		m.c.After(func() {
			m.loadCollection(coll)
			m.openSave()
		})
	}
	menu.Sub("移动到分组", func(to *ui.MenuItems) {
		current := ""
		if coll >= 0 && coll < len(m.collections) {
			current = m.collections[coll].Group
		}
		if current != "" {
			if to.Item("移出分组").Clicked() {
				m.c.After(func() { m.moveCollTo(coll, "") })
			}
		}
		for _, g := range m.groupNames() {
			gg := g
			if to.Item(gg).Checked(gg == current).Clicked() {
				m.c.After(func() { m.moveCollTo(coll, gg) })
			}
		}
	})
	menu.Separator()
	if menu.Item("删除").Icon(icoTrash).Destructive().Clicked() {
		m.c.After(func() {
			m.deleteCollIdx, m.deleteCollOpen = coll, true
		})
	}
}

// groupMenuItems is a folder row's context menu. Running a folder runs its
// requests and everything inside its subfolders.
func (m *model) groupMenuItems(menu *ui.MenuItems, name string) {
	if menu.Item("新建接口").Icon(icoPlus).Clicked() {
		m.c.After(func() { m.newInGroup(name) })
	}
	if menu.Item("新建子分组").Icon(icoFolder).Clicked() {
		m.c.After(func() { m.openNewGroupDialog(name) })
	}
	if menu.Item("分组鉴权…").Icon(icoLock).Clicked() {
		m.c.After(func() { m.openGroupAuthDialog(name) })
	}
	if menu.Item("运行分组").Icon(icoPlay).Clicked() {
		var members []int
		for i, s := range m.collections {
			if s.Group == name || strings.HasPrefix(s.Group, name+"/") {
				members = append(members, i)
			}
		}
		m.c.After(func() { m.startRun(members) })
	}
	if menu.Item("数据驱动运行…").Icon(icoFolder).Clicked() {
		var members []int
		for i, s := range m.collections {
			if s.Group == name || strings.HasPrefix(s.Group, name+"/") {
				members = append(members, i)
			}
		}
		m.c.After(func() { m.openDataRun(members) })
	}
	if name == "未分组" {
		return
	}
	if menu.Item("重命名").Clicked() {
		m.c.After(func() { m.openGroupDialog(name) })
	}
	if menu.Item("删除分组").Icon(icoTrash).Destructive().Clicked() {
		m.c.After(func() { m.deleteGroup(name) })
	}
}

func (m *model) groupIndex(name string) int {
	for i, g := range m.groups {
		if g == name {
			return i
		}
	}
	return -1
}

// openNewGroupDialog opens the 新建分组 dialog for a folder nested under
// parent (an empty parent makes a root-level folder).
func (m *model) openNewGroupDialog(parent string) {
	m.groupRename = ""
	m.groupParent = parent
	m.groupName = ""
	m.groupOpen = true
}

// openGroupDialog opens the 重命名分组 dialog for the folder at path old.
func (m *model) openGroupDialog(old string) {
	m.groupRename = old
	m.groupParent = parentOf(old)
	m.groupName = baseName(old)
	m.groupOpen = true
}

// confirmGroupDialog applies the group dialog: create a folder under the
// dialog's parent, or rename one — subfolders and members follow the new path.
func (m *model) confirmGroupDialog() {
	name := strings.TrimSpace(m.groupName)
	if name == "" {
		m.toaster.Show("缺少名称", "请输入分组名称", ui.ToastError)
		return
	}
	if name == "未分组" {
		m.toaster.Show("保留名称", "未分组 是系统分组，请换个名称", ui.ToastError)
		return
	}
	if strings.Contains(name, "/") {
		m.toaster.Show("名称有误", "分组名称里不能有 /", ui.ToastError)
		return
	}
	path := joinPath(m.groupParent, name)
	if m.groupRename == "" {
		if m.groupIndex(path) >= 0 {
			m.toaster.Show("已有同名分组", name, ui.ToastError)
			return
		}
		m.groups = append(m.groups, path)
	} else if path != m.groupRename {
		if m.groupIndex(path) >= 0 {
			m.toaster.Show("已有同名分组", name, ui.ToastError)
			return
		}
		// A folder a legacy file only references becomes a listed one here,
		// and everything under the old path follows the new one.
		if i := m.groupIndex(m.groupRename); i >= 0 {
			m.groups[i] = path
		} else {
			m.groups = append(m.groups, path)
		}
		for i, g := range m.groups {
			if strings.HasPrefix(g, m.groupRename+"/") {
				m.groups[i] = path + strings.TrimPrefix(g, m.groupRename)
			}
		}
		for i, s := range m.collections {
			if s.Group == m.groupRename {
				m.collections[i].Group = path
			} else if strings.HasPrefix(s.Group, m.groupRename+"/") {
				m.collections[i].Group = path + strings.TrimPrefix(s.Group, m.groupRename)
			}
		}
		m.remapGroupAuth(m.groupRename, path)
		if m.collapsed[m.groupRename] {
			delete(m.collapsed, m.groupRename)
			m.collapsed[path] = true
		}
	}
	m.groupRename = ""
	m.groupParent = ""
	m.groupOpen = false
	m.rebuildCollRows()
	m.persist()
	m.toaster.Show("已保存", name, ui.ToastSuccess)
}

// deleteGroup removes a folder and its subfolders; their requests fall back
// to the folder's own parent, or to the root.
func (m *model) deleteGroup(path string) {
	if m.groupIndex(path) < 0 {
		return
	}
	fallback := parentOf(path)
	var kept []string
	for _, g := range m.groups {
		if g != path && !strings.HasPrefix(g, path+"/") {
			kept = append(kept, g)
		}
	}
	m.groups = kept
	for j, s := range m.collections {
		if s.Group == path || strings.HasPrefix(s.Group, path+"/") {
			m.collections[j].Group = fallback
		}
	}
	m.dropGroupAuth(path)
	delete(m.collapsed, path)
	for c := range m.collapsed {
		if strings.HasPrefix(c, path+"/") {
			delete(m.collapsed, c)
		}
	}
	m.rebuildCollRows()
	m.persist()
	m.toaster.Show("已删除分组", baseName(path), ui.ToastSuccess)
}

// moveCollTo puts a saved request in a group; an empty name moves it to the
// tree's root. The target unfolds, so what was just moved is visible.
func (m *model) moveCollTo(coll int, group string) {
	if coll < 0 || coll >= len(m.collections) || m.collections[coll].Group == group {
		return
	}
	m.collections[coll].Group = group
	if group != "" {
		delete(m.collapsed, group)
	}
	m.rebuildCollRows()
	m.persist()
}

func (m *model) openSave() {
	if strings.TrimSpace(m.t().url) == "" {
		m.toaster.Show("缺少 URL", "请先输入请求地址", ui.ToastError)
		return
	}
	m.saveOptions = append([]string{"未分组"}, m.groups...)
	m.saveGroup = "未分组"
	m.saveName = ""
	if e, ok := m.editingEntry(); ok {
		m.saveName = e.Name
		if e.Group != "" {
			m.saveGroup = e.Group
		}
	}
	m.saveOpen = true
}

// editingEntry is the collection entry the editor holds, if any.
func (m *model) editingEntry() (savedRequest, bool) {
	if m.t().editing >= 0 && m.t().editing < len(m.collections) {
		return m.collections[m.t().editing], true
	}
	return savedRequest{}, false
}

// newInGroup appends an empty request to a folder and opens it in a new tab:
// the user fills it in and saves, which updates the entry in place.
func (m *model) newInGroup(group string) {
	s := savedRequest{Name: "新建接口", Method: "GET", Group: group}
	m.collections = append(m.collections, s)
	t := m.openTab()
	t.editing = len(m.collections) - 1
	t.applySaved(s)
	m.rebuildCollRows()
	m.persist()
	m.toaster.Show("已新建接口", "编辑后点 保存修改 收入 "+group, ui.ToastSuccess)
}

// loadCollection brings a saved request into a tab: the tab already editing
// this entry comes to the front, anything else opens in a new one — clicking
// through the collection never tramples an in-progress request.
func (m *model) loadCollection(i int) {
	if i < 0 || i >= len(m.collections) {
		return
	}
	for k := range m.tabs {
		if m.tabs[k].editing == i {
			m.tabIdx = k
			return
		}
	}
	t := m.openTab()
	t.editing = i // the tab now holds this entry: a save updates it in place
	t.applySaved(m.collections[i])
	m.toaster.Show("已加载", m.collections[i].Name, ui.ToastSuccess)
}

// deleteCollection removes a saved request from the collection list, keeping
// every tab's entry index honest when the list shifts.
func (m *model) deleteCollection(i int) {
	if i < 0 || i >= len(m.collections) {
		return
	}
	name := m.collections[i].Name
	for k := range m.tabs {
		if m.tabs[k].editing == i {
			m.tabs[k].editing = -1
		} else if m.tabs[k].editing > i {
			m.tabs[k].editing--
		}
	}
	m.collections = append(m.collections[:i], m.collections[i+1:]...)
	m.rebuildCollRows()
	m.persist()
	m.toaster.Show("已删除", name, ui.ToastSuccess)
}

// duplicateCollection appends a copy of a saved request right after it — the
// user edits the copy without touching the original. Every tab editing an
// entry after the insert point follows the shift.
func (m *model) duplicateCollection(i int) {
	if i < 0 || i >= len(m.collections) {
		return
	}
	dup := m.collections[i]
	dup.Name = m.collections[i].Name + " 副本"
	dup.Time = ""
	m.collections = append(m.collections[:i+1], append([]savedRequest{dup}, m.collections[i+1:]...)...)
	for k := range m.tabs {
		if m.tabs[k].editing > i {
			m.tabs[k].editing++
		}
	}
	m.rebuildCollRows()
	m.persist()
	m.toaster.Show("已复制接口", dup.Name, ui.ToastSuccess)
}
