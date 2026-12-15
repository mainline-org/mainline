package hub

import "strings"

// Hub UI internationalisation. Keeps the same model and rendering
// pipeline; renders the static site twice, once per supported
// language. The intent CONTENT (intent title / what / why /
// decisions / risks / anti_patterns) stays in whatever language
// the user sealed it with — that's the AGENTS.md language rule.
// Only the UI chrome (nav, section headers, button labels, aging
// units) is translated.
//
// Why a flat map and not gettext / go-i18n: Hub is a static site
// with a fixed, small string set; the dependency cost of a real
// i18n library is not worth it. New strings are added by editing
// translations[] in Go, not by external .po files.

const (
	LangEN = "en"
	LangZH = "zh"
)

// SupportedLanguages is the canonical list driving the second-pass
// render. Order matters for the header toggle (en first → zh
// renders the toggle as "中文").
var SupportedLanguages = []string{LangEN, LangZH}

// LanguageLabel is what each language calls itself in the
// language-toggle button. Self-naming so a Chinese reader sees
// "English" to switch to it, an English reader sees "中文".
var LanguageLabel = map[string]string{
	LangEN: "English",
	LangZH: "中文",
}

// translations holds every UI string used in any template. Keys are
// dot-namespaced so a future extraction tool could lift them. New
// keys go here, not inline in templates.
var translations = map[string]map[string]string{
	"ws.gaps":                {LangEN: "commits without a direct record", LangZH: "笔提交缺少直接记录"},
	"ws.window":              {LangEN: "Window", LangZH: "最近"},
	"ws.commitUnit":          {LangEN: "commits", LangZH: "笔提交"},
	"ws.direct":              {LangEN: "linked", LangZH: "直接关联"},
	"ws.skipped":             {LangEN: "skipped", LangZH: "按规则跳过"},
	"ws.group":               {LangEN: "source groups", LangZH: "组来源"},
	"ws.ratio":               {LangEN: "Direct coverage", LangZH: "直接覆盖"},
	"ws.proposals":           {LangEN: "Older proposals", LangZH: "旧提案核查"},
	"ws.separate":            {LangEN: "Outside coverage", LangZH: "独立于覆盖率"},
	"ws.same_pr":             {LangEN: "Commits in a PR with a record", LangZH: "同一 PR 已有变更记录"},
	"ws.import_failed":       {LangEN: "Contributor import failed", LangZH: "外部贡献导入失败"},
	"ws.merge_review":        {LangEN: "Merge within a branch", LangZH: "分支内的合并"},
	"ws.missing_record":      {LangEN: "Check the PR record", LangZH: "待核对 PR 记录"},
	"ws.unattributed":        {LangEN: "Check this commit", LangZH: "待核对的提交"},
	"ws.same_pr.note":        {LangEN: "A record is linked to the tip or merge. These commits still have no direct link. Compare the scope before adding explanations.", LangZH: "分支末次提交或合并提交已有记录。这些提交仍缺少直接关联，先核对整次变更能否解释它们。"},
	"ws.import_failed.note":  {LangEN: "The PR names an intent missing from the synced view. The import bot reported failure. Verify the contributor’s record and retry the import once for the PR.", LangZH: "PR 正文引用的意图未出现在同步视图里，导入机器人也报告了失败。先核对贡献者的记录与提交，再按 PR 重试一次导入。"},
	"ws.merge_review.note":   {LangEN: "Review the merge resolution for independent decisions. A merge alone is insufficient to skip a commit.", LangZH: "核对冲突解决是否引入独立决策。合并提交仍需按内容判断是否可以跳过。"},
	"ws.missing_record.note": {LangEN: "No direct note was found on the PR merge or tip in this window. Verify any contributor import before writing a new record.", LangZH: "窗口内的合并提交和分支末次提交都未找到直接记录。请先核对外部贡献是否完成导入。"},
	"ws.unattributed.note":   {LangEN: "No verified PR grouping was found in this window. Review the diff and existing records together.", LangZH: "窗口内没有找到可靠的 PR 归属。请结合代码差异和已有记录核对。"},
	"ws.draft":               {LangEN: "Open draft", LangZH: "开放草稿"},
	"ws.open":                {LangEN: "Open", LangZH: "开放中"},
	"ws.prHead":              {LangEN: "This proposal is still the exact head of an open PR. Check review progress with its author.", LangZH: "这条提案的提交仍是开放 PR 的最新提交。请和作者核对评审进展。"},
	"ws.prUnknown":           {LangEN: "No open PR head was verified. Check the remote and ask the author before changing the proposal.", LangZH: "尚未核实它是否对应开放的 PR。请先查看远端并向作者确认，再决定如何处理。"},
	"ws.offline":             {LangEN: "Local Git only. Add --github to verify remote evidence.", LangZH: "仅查看本地 Git。可用 --github 核对远端依据。"},
	"ws.checked":             {LangEN: "Checked", LangZH: "已核对"},
	"ws.partialGithub":       {LangEN: "Some GitHub information is unavailable", LangZH: "部分 GitHub 信息不可用"},
	"ws.sourceUnavailable":   {LangEN: "GitHub information unavailable", LangZH: "无法核对 GitHub"},
	"ws.noGaps":              {LangEN: "No missing direct records in this window.", LangZH: "本窗口没有缺少直接记录的提交。"},
	"ws.bot":                 {LangEN: "Import bot comment", LangZH: "导入机器人留言"},
	"ws.checkHistory":        {LangEN: "View commit details", LangZH: "逐笔查看提交"},
	"ws.recorded":            {LangEN: "Linked records", LangZH: "关联记录"},
	"ws.links":               {LangEN: "Evidence", LangZH: "核查依据"},
	"ws.merge":               {LangEN: "Merge", LangZH: "合并提交"},
	"ws.tip":                 {LangEN: "Head", LangZH: "分支末次提交"},
	"ws.raw":                 {LangEN: "Direct counts are retained.", LangZH: "保留原始计数。"},
	"ws.base":                {LangEN: "Base", LangZH: "对比基准"},
	"ws.rangeTitle":          {LangEN: "What changed", LangZH: "变更摘要"},
	"ws.nonMerges":           {LangEN: "non-merge commits", LangZH: "笔非合并提交"},
	"ws.bySource":            {LangEN: "Interfaces, rules and structure", LangZH: "接口、规则与结构"},
	"ws.summary":             {LangEN: "Change records", LangZH: "变更记录"},
	"ws.checkRule":           {LangEN: "A check was added. Its presence alone does not imply new execution behavior.", LangZH: "新增的是检查规则，是否改变执行逻辑还要核对流程差异。"},
	"ws.stable":              {LangEN: "Unchanged", LangZH: "未变"},
	"ws.allChanges":          {LangEN: "Full comparison and history", LangZH: "完整对比与历史记录"},
	"ws.relationships":       {LangEN: "Relationship changes", LangZH: "关系变化"},
	"ws.apiSig":              {LangEN: "Recorded interface", LangZH: "已记录的接口"},
	"ws.seeRange":            {LangEN: "Open comparison", LangZH: "查看对比"},
	"ws.nonPr":               {LangEN: "Git revisions", LangZH: "版本对比"},
	"ws.updated":             {LangEN: "Changed", LangZH: "有变化"},
	"ws.method":              {LangEN: "Implementation", LangZH: "实现"},
	"ws.inReview":            {LangEN: "Check the related commits", LangZH: "核查关联提交"},
	"ws.codeStructure":       {LangEN: "Code", LangZH: "代码"},
	"ws.system":              {LangEN: "System", LangZH: "系统"},
	"ws.design":              {LangEN: "Team design", LangZH: "团队设计"},
	"ws.empty":               {LangEN: "No additional evidence", LangZH: "暂无其他依据"},
	"ws.before":              {LangEN: "Before", LangZH: "变更前"},
	"ws.afterChange":         {LangEN: "After", LangZH: "变更后"},
	"ws.tasks":               {LangEN: "Main tasks", LangZH: "主要任务"},
	"ws.systems":             {LangEN: "System & flows", LangZH: "系统与流程"},
	"ws.changes":             {LangEN: "Compare changes", LangZH: "变更对比"},
	"ws.review":              {LangEN: "Review records", LangZH: "记录核查"},
	"ws.more":                {LangEN: "More", LangZH: "更多"},
	"ws.choose":              {LangEN: "Choose a flow", LangZH: "选择流程"},
	"ws.map":                 {LangEN: "Map", LangZH: "关系图"},
	"ws.order":               {LangEN: "Sequence", LangZH: "执行顺序"},
	"ws.branches":            {LangEN: "Branches", LangZH: "处理分支"},
	"ws.cases":               {LangEN: "Outcomes", LangZH: "返回结果"},
	"ws.mapTitle":            {LangEN: "How components interact", LangZH: "组件如何协作"},
	"ws.sequence":            {LangEN: "Key calls in source order", LangZH: "关键调用 · 按源码排序"},
	"ws.branchesTitle":       {LangEN: "Possible handlers", LangZH: "可能的处理分支"},
	"ws.partial":             {LangEN: "Entry and handler only", LangZH: "仅定位到入口和处理函数"},
	"ws.snapshot":            {LangEN: "Git snapshot", LangZH: "Git 快照"},
	"ws.static":              {LangEN: "Static analysis", LangZH: "静态分析"},
	"ws.rules":               {LangEN: "Team rule matched", LangZH: "团队规则已匹配"},
	"ws.related":             {LangEN: "Related tests", LangZH: "相关测试"},
	"ws.source":              {LangEN: "Source", LangZH: "源码"},
	"ws.why":                 {LangEN: "Decision", LangZH: "决策"},
	"ws.flowDecision":        {LangEN: "Decision linked to the whole flow", LangZH: "此决策关联到整个流程"},
	"ws.code":                {LangEN: "Source evidence", LangZH: "源码证据"},
	"ws.testsHint":           {LangEN: "Test references only. Execution results are unavailable.", LangZH: "这里只列出测试位置，未执行这些测试。"},
	"ws.noTests":             {LangEN: "No matching test reference found.", LangZH: "没有找到相关测试。"},
	"ws.noDecision":          {LangEN: "No linked decision at this revision.", LangZH: "该版本没有可核实的关联决策。"},
	"ws.scope":               {LangEN: "Only the selected revision is shown.", LangZH: "当前显示所选版本。"},
	"ws.decision":            {LangEN: "Recorded decision", LangZH: "已记录的决策"},
	"ws.fullMap":             {LangEN: "Full architecture", LangZH: "完整架构"},
	"ws.relatedLinks":        {LangEN: "more links", LangZH: "条其他关系"},
	"ws.switch":              {LangEN: "View", LangZH: "视图切换"},
	"ws.back":                {LangEN: "Flow overview", LangZH: "返回流程概览"},
	"ws.staticHint":          {LangEN: "Projection from the source conditions", LangZH: "根据源码条件推演"},
	"ws.scenario":            {LangEN: "What if", LangZH: "条件推演"},
	"ws.changed":             {LangEN: "Success with changes", LangZH: "成功且有新增"},
	"ws.no-change":           {LangEN: "Success without changes", LangZH: "成功但无新增"},
	"ws.disabled":            {LangEN: "Option off", LangZH: "关闭自动关联"},
	"ws.without-repeat":      {LangEN: "Remove the second call", LangZH: "假设移除第二次调用"},
	"ws.skip":                {LangEN: "Skipped", LangZH: "跳过"},
	"ws.repeatRisk":          {LangEN: "Removing the second call would break this rule.", LangZH: "移除第二次调用会违反这条规则。"},
	"ws.repeatWhy":           {LangEN: "Why does this run twice?", LangZH: "为什么这里要调用两次？"},
	"ws.once":                {LangEN: "Why does this run once?", LangZH: "为什么这里只调用一次？"},
	"ws.moreFlow":            {LangEN: "Full sequence, tests and decision history", LangZH: "完整流程、相关测试与决策历史"},
	"ws.all":                 {LangEN: "System map and all flows", LangZH: "系统全图与流程目录"},
	"ws.activity":            {LangEN: "Team activity and files", LangZH: "团队活动与文件"},
	"ws.after":               {LangEN: "After", LangZH: "之后"},
	"ws.details":             {LangEN: "Inspect evidence", LangZH: "查看依据"},
	"ws.unknown":             {LangEN: "Unverified", LangZH: "未核实"},
	"ws.command":             {LangEN: "Command signature", LangZH: "命令签名"},
	"ws.team":                {LangEN: "Team link", LangZH: "团队关联"},
	"ws.api":                 {LangEN: "API signature", LangZH: "接口签名"},
	"ws.function":            {LangEN: "Function signature", LangZH: "函数签名"},
	"ws.error_code":          {LangEN: "Error code", LangZH: "错误码"},
	"ws.matched":             {LangEN: "Matched", LangZH: "已匹配"},
	"ws.drift":               {LangEN: "Rule differs from code", LangZH: "规则与代码不一致"},
	"ws.unverified":          {LangEN: "Unverified", LangZH: "待核实"},
	"ws.merged":              {LangEN: "Merged", LangZH: "已合并"},
	"ws.proposed":            {LangEN: "Proposed", LangZH: "提议中"},
	"ws.sealed_local":        {LangEN: "Sealed locally", LangZH: "已在本地封存"},
	"ws.flow":                {LangEN: "Flow", LangZH: "流程"},
	"ws.rule":                {LangEN: "Rule", LangZH: "规则"},
	"ws.state":               {LangEN: "State", LangZH: "状态"},
	"ws.skipStep":            {LangEN: "This step is skipped under the selected condition.", LangZH: "当前条件下会跳过这一步。"},
	"ws.locate":              {LangEN: "Open component", LangZH: "查看组件"},
	"ws.documented":          {LangEN: "Documented outcome", LangZH: "接口文档记录"},
	"ws.cli":                 {LangEN: "Copy command", LangZH: "复制命令"},
	"ws.copied":              {LangEN: "Copied", LangZH: "已复制"},
	"ws.proof":               {LangEN: "Evidence", LangZH: "依据"},
	"ws.showFlow":            {LangEN: "Open flow", LangZH: "查看流程"},
	"ws.additional":          {LangEN: "Other views", LangZH: "更多视图"},
	"nav.flows":              {LangEN: "Flows", LangZH: "流程"},
	"nav.behavior":           {LangEN: "Behavior", LangZH: "行为与规则"},
	"nav.evolution":          {LangEN: "Evolution", LangZH: "变更与演进"},
	"nav.decisions":          {LangEN: "Decisions", LangZH: "设计决策"},
	"ins.work":               {LangEN: "Engineering", LangZH: "工程活动"},
	"ins.map":                {LangEN: "System map", LangZH: "系统地图"},
	"ins.recent":             {LangEN: "Recent changes", LangZH: "最近变更"},
	"ins.compare":            {LangEN: "Compare versions", LangZH: "比较版本"},
	"ins.open":               {LangEN: "Explore flow", LangZH: "查看流程"},
	"ins.all":                {LangEN: "All flows", LangZH: "全部流程"},
	"ins.filter":             {LangEN: "Filter this page", LangZH: "筛选本页"},
	"ins.overview":           {LangEN: "Business view", LangZH: "业务视角"},
	"ins.technical":          {LangEN: "Technical sequence", LangZH: "技术时序"},
	"ins.next":               {LangEN: "Related reads", LangZH: "后续查询"},
	"ins.source":             {LangEN: "Source evidence", LangZH: "源码证据"},
	"ins.decision":           {LangEN: "Why this works this way", LangZH: "为什么这样设计"},
	"ins.history":            {LangEN: "Change history", LangZH: "变更历史"},
	"ins.tests":              {LangEN: "Related tests", LangZH: "相关测试"},
	"ins.tests_note":         {LangEN: "References in tests do not establish that a test ran or passed.", LangZH: "仅列出相关测试，运行结果请查 CI。"},
	"ins.no_tests":           {LangEN: "No matching test reference found.", LangZH: "未找到匹配的测试引用。"},
	"ins.no_flows":           {LangEN: "No supported entry points at this revision. Add a team flow in .mainline/architecture.json or inspect the source structure.", LangZH: "此版本未识别到支持的入口。可在 .mainline/architecture.json 补充团队流程，或查看代码结构。"},
	"ins.unknown":            {LangEN: "No linked decision in this snapshot.", LangZH: "此快照未关联到决策。"},
	"ins.none":               {LangEN: "No matching records at this revision.", LangZH: "此版本未找到匹配记录。"},
	"ins.states":             {LangEN: "State transitions", LangZH: "状态转换"},
	"ins.rules":              {LangEN: "Rules and evidence", LangZH: "规则与证据"},
	"ins.guards":             {LangEN: "Current human-confirmed guards", LangZH: "当前人工确认的约束"},
	"ins.rules_note":         {LangEN: "A source check only matches a code pattern. Human-confirmed guards are shown separately.", LangZH: "源码检查只核对代码模式。人工确认的约束单独列出。"},
	"ins.timeline_note":      {LangEN: "Changes reachable from this Git revision, newest first. Labels reflect the current synced review status.", LangZH: "按 Git 历史从新到旧展示此版本可追溯的变更。状态来自当前同步记录。"},
	"ins.range":              {LangEN: "Changes in this range", LangZH: "本次变更"},
	"ins.changes":            {LangEN: "Behavior and interface changes", LangZH: "行为与接口变化"},
	"ins.stable":             {LangEN: "No structural changes detected.", LangZH: "未发现组件或依赖关系变化。"},
	"ins.no_behavior":        {LangEN: "No detected flow, rule or state changes. Check the recorded changes below.", LangZH: "未识别到流程、规则或状态差异。请同时查看下方的变更记录。"},
	"ins.no_records":         {LangEN: "No linked change records in this range. Other behavior may have changed.", LangZH: "此范围没有关联的变更记录，仍可能存在未记录的行为变化。"},
	"ins.recorded":           {LangEN: "Recorded behavior", LangZH: "记录的行为"},
	"ins.migration":          {LangEN: "Migration notes", LangZH: "迁移说明"},
	"ins.design":             {LangEN: "Design notes", LangZH: "架构说明"},
	"ins.matched":            {LangEN: "Code pattern found", LangZH: "已匹配代码模式"},
	"ins.drift":              {LangEN: "Design check failed", LangZH: "设计检查未通过"},
	"ins.unverified":         {LangEN: "Unverified", LangZH: "未核实"},
	"ins.literal":            {LangEN: "Matching code literal", LangZH: "找到同名常量或字符串"},
	"ins.team":               {LangEN: "Team design", LangZH: "团队设计"},
	"ins.inferred":           {LangEN: "Inferred from source", LangZH: "源码推断"},
	"ins.documentation":      {LangEN: "API documentation", LangZH: "接口注释"},
	"ins.before":             {LangEN: "Before", LangZH: "变更前"},
	"ins.after":              {LangEN: "After", LangZH: "变更后"},
	"ins.past":               {LangEN: "Open full record", LangZH: "查看完整记录"},
	"ins.removed":            {LangEN: "Removed", LangZH: "已移除"},
	"ins.updated":            {LangEN: "Changed", LangZH: "已修改"},
	"ins.added":              {LangEN: "Added", LangZH: "已新增"},
	"ins.topology":           {LangEN: "Components and relationships", LangZH: "组件与依赖"},
	"ins.nobase":             {LangEN: "No comparison base available. Use --architecture-base to select one.", LangZH: "未找到比较基线。可通过 --architecture-base 指定。"},
	"ins.record_scope":       {LangEN: "A historical decision may have been replaced. Verify it against this revision.", LangZH: "历史决策可能已被替代，请对照当前版本确认。"},
	"ins.documented":         {LangEN: "Documented outcomes", LangZH: "接口说明中的结果"},
	"ins.sequence_note":      {LangEN: "Possible steps in source order. A request can stop early or take a different branch.", LangZH: "按源码顺序列出可能的步骤。请求可提前返回或走其他分支。"},
	"ins.show_all_tests":     {LangEN: "Show all test references", LangZH: "查看全部测试引用"},
	"ins.verified_revision":  {LangEN: "Selected revision", LangZH: "所选版本"},
	"ins.linked":             {LangEN: "Related flows", LangZH: "关联流程"},
	"ins.full":               {LangEN: "Read decision", LangZH: "查看决策"},
	"ins.rejected":           {LangEN: "Other options", LangZH: "其他方案"},
	"ins.rule":               {LangEN: "Rule", LangZH: "规则"},
	"ins.state":              {LangEN: "State", LangZH: "状态"},
	"ins.evidence_note":      {LangEN: "Select a step for its evidence and related decisions.", LangZH: "选择步骤可查看对应证据与相关决策。"},
	// Top-bar / sidebar
	"header.tagline": {
		LangEN: "System behavior and engineering decisions",
		LangZH: "系统行为与工程决策",
	},
	"header.main_at": {
		LangEN: "main",
		LangZH: "main 分支",
	},
	"header.generated": {
		LangEN: "generated",
		LangZH: "生成于",
	},
	"nav.dashboard":        {LangEN: "Dashboard", LangZH: "总览"},
	"nav.intents":          {LangEN: "All intents", LangZH: "全部 intent"},
	"nav.open_work":        {LangEN: "Open work", LangZH: "进行中"},
	"nav.review_queue":     {LangEN: "Review queue", LangZH: "待审"},
	"nav.files":            {LangEN: "Files", LangZH: "文件"},
	"nav.risk_review":      {LangEN: "Constraints & risks", LangZH: "约束与风险"},
	"nav.coverage":         {LangEN: "Coverage", LangZH: "覆盖率"},
	"nav.digest":           {LangEN: "Digest", LangZH: "周报"},
	"arch.changed":         {LangEN: "Changed files", LangZH: "包含变更文件"},
	"arch.import_label":    {LangEN: "imports", LangZH: "导入"},
	"nav.architecture":     {LangEN: "Architecture", LangZH: "架构"},
	"arch.revision":        {LangEN: "Git revision", LangZH: "Git 版本"},
	"arch.code":            {LangEN: "Current code", LangZH: "当前代码"},
	"arch.design":          {LangEN: "Team design", LangZH: "团队设计"},
	"arch.diff":            {LangEN: "Design changes", LangZH: "设计变更"},
	"arch.scan_scope":      {LangEN: "Components group tracked files by directory. Edges show repository-local Go imports across components; they do not establish runtime calls.", LangZH: "按目录组织 Git 已跟踪文件。连线表示仓库内跨组件的 Go 导入关系，运行时调用需另行核验。"},
	"arch.skipped":         {LangEN: "Go files skipped because imports could not be parsed", LangZH: "无法解析导入而跳过的 Go 文件数"},
	"arch.files":           {LangEN: "files", LangZH: "个文件"},
	"arch.imports":         {LangEN: "Go import relationships", LangZH: "Go 导入关系"},
	"arch.import_evidence": {LangEN: "Importing files", LangZH: "导入方文件"},
	"arch.no_imports":      {LangEN: "No cross-component Go imports detected.", LangZH: "未发现跨组件 Go 导入。"},
	"arch.authored":        {LangEN: "Versioned design source", LangZH: "版本化设计来源"},
	"arch.no_design":       {LangEN: "This Git revision has no team design file.", LangZH: "此 Git 版本没有团队设计文件。"},
	"arch.base":            {LangEN: "Compared with", LangZH: "比较基线"},
	"arch.added":           {LangEN: "Added", LangZH: "新增"},
	"arch.removed":         {LangEN: "Removed", LangZH: "移除"},
	"arch.updated":         {LangEN: "Updated", LangZH: "修改"},
	"arch.no_diff":         {LangEN: "No team design changes.", LangZH: "团队设计无变更。"},
	"arch.impact":          {LangEN: "Change impact", LangZH: "影响范围"},
	"arch.impact_scope":    {LangEN: "Changed files mapped onto this exported architecture snapshot", LangZH: "将变更文件映射到此架构快照"},
	"arch.decisions":       {LangEN: "Read the recorded decisions", LangZH: "查看已记录的决策"},
	"nav.relationships":    {LangEN: "Relationships", LangZH: "关系图"},
	"nav.data":             {LangEN: "Data", LangZH: "数据"},

	// System architecture
	"arch.preview_more":       {LangEN: "more components in the full view.", LangZH: "个其他组件可在完整视图查看。"},
	"arch.flows":              {LangEN: "Business flows", LangZH: "业务流程"},
	"arch.flow_scope":         {LangEN: "Source-derived paths are estimates. Team flows are versioned in the repository.", LangZH: "源码推断展示可能路径。团队维护的流程随仓库版本保存。"},
	"arch.system_changes":     {LangEN: "Relationship changes", LangZH: "关系变更"},
	"arch.process":            {LangEN: "service process", LangZH: "服务进程"},
	"arch.system":             {LangEN: "System architecture", LangZH: "系统架构"},
	"arch.open":               {LangEN: "Open architecture", LangZH: "打开架构"},
	"arch.related_changes":    {LangEN: "Related changes in this view", LangZH: "相关变更"},
	"arch.highlight":          {LangEN: "Highlight", LangZH: "高亮"},
	"arch.code_overview":      {LangEN: "Showing tracked components and repository-local Go imports.", LangZH: "此图展示 Git 跟踪的代码组件及仓库内的 Go 导入关系。"},
	"arch.authored_overview":  {LangEN: "A versioned team design is available at this revision.", LangZH: "此版本提供团队维护的架构设计。"},
	"arch.system_empty":       {LangEN: "No supported framework roles were detected in this Git revision.", LangZH: "此 Git 版本未检测到受支持的框架角色。"},
	"arch.system_scope":       {LangEN: "Roles and relationships are derived from Go source. Live deployment and traffic require separate verification.", LangZH: "组件和关系来自 Go 源码。实际部署与流量需另行核验。"},
	"arch.source_package":     {LangEN: "Source package", LangZH: "源码包"},
	"arch.system_connections": {LangEN: "Relationships and source evidence", LangZH: "关系与源码证据"},

	// Dashboard (index page)
	"dashboard.eyebrow": {
		LangEN: "Project intent map",
		LangZH: "项目 intent 全景",
	},
	"dashboard.headline": {
		LangEN: "What changed, why it changed, and what needs attention.",
		LangZH: "改了什么、为什么改、现在哪里需要注意。",
	},
	"dashboard.lead": {
		LangEN: "Hub is the human reading surface for Mainline intent memory. Use it to review pending work, understand file-level constraints, and orient around important decisions. Use the CLI when you need to act: start, seal, lint, sync, or retrieve context.",
		LangZH: "Hub 是 Mainline intent memory 的人类阅读入口。用它理解项目状态、review 待审 intent、查看文件背后的历史约束和重要决策。需要 start / seal / lint / sync / context 时，再回到 CLI 执行动作。",
	},
	"dashboard.sealed_intents": {LangEN: "sealed intents", LangZH: "已封存 intents"},
	"dashboard.open":           {LangEN: "open", LangZH: "进行中"},
	"dashboard.proposed":       {LangEN: "proposed", LangZH: "提案中"},
	"dashboard.with_risks":     {LangEN: "with constraints or risks", LangZH: "带约束或风险"},

	"team_health.label":     {LangEN: "Current attention status", LangZH: "当前关注状态"},
	"team_health.healthy":   {LangEN: "Good overall", LangZH: "整体良好"},
	"team_health.attention": {LangEN: "Needs attention", LangZH: "需要注意"},
	"team_health.critical":  {LangEN: "Critical", LangZH: "严重"},
	"team_health.partial":   {LangEN: "Partial data", LangZH: "数据不完整"},

	"metric.open_work":            {LangEN: "Open work", LangZH: "进行中工作"},
	"metric.review_queue":         {LangEN: "Review queue", LangZH: "待审队列"},
	"metric.risk_bearing_intents": {LangEN: "Intents with constraints or risks", LangZH: "带约束或风险的 intents"},
	"metric.files_with_history":   {LangEN: "Files with history", LangZH: "有历史的文件"},
	"metric.oldest_prefix":        {LangEN: "oldest", LangZH: "最久"},
	"metric.proposed_suffix":      {LangEN: "proposed", LangZH: "提案"},

	"section.needs_attention": {LangEN: "Needs attention", LangZH: "需要关注"},
	"section.needs_attention_empty": {
		LangEN: "No proposed intents, unacknowledged constraints, or recently merged intents to highlight.",
		LangZH: "暂无需要重点关注的提案、未确认约束或新合并的 intent。",
	},
	"section.decision_hotspots": {LangEN: "Decision hotspots", LangZH: "决策热点文件"},
	"section.decision_hotspots_lead": {
		LangEN: "Files with the most intent history. These are areas with concentrated decisions, constraints, or repeated changes.",
		LangZH: "intent 历史最多的文件。这些区域聚集了决策、约束，或者反复变更。",
	},
	"section.decision_hotspots_empty": {
		LangEN: "No file fingerprints recorded yet.",
		LangZH: "还没有文件 fingerprint 记录。",
	},

	"section.intent_coverage": {LangEN: "Intent coverage", LangZH: "Intent 覆盖率"},
	"section.review_aging":    {LangEN: "Review queue aging", LangZH: "待审时长"},
	"section.risk_radar":      {LangEN: "Constraints & risks needing review", LangZH: "需要 review 的约束与风险"},

	"coverage.unavailable_headline": {
		LangEN: "Coverage data unavailable in this Hub build.",
		LangZH: "本次 Hub 构建未携带覆盖率数据。",
	},
	"coverage.unavailable_hint_prefix": {
		LangEN: "Run",
		LangZH: "运行",
	},
	"coverage.unavailable_hint_suffix": {
		LangEN: "on the same repo to see uncovered commits with rescue options.",
		LangZH: "在同一仓库下查看未覆盖的 commit 与补救建议。",
	},
	"coverage.covered_suffix":      {LangEN: "covered", LangZH: "已覆盖"},
	"coverage.uncovered_commits":   {LangEN: "uncovered commit", LangZH: "未覆盖 commit"},
	"coverage.high_risk_uncovered": {LangEN: "possibly high-impact uncovered change", LangZH: "可能高影响的未覆盖变更"},

	"coverage.eyebrow": {LangEN: "Coverage", LangZH: "覆盖率"},
	"coverage.headline": {
		LangEN: "How much of main is captured by sealed intents.",
		LangZH: "main 上有多少 commit 被已封存 intent 覆盖。",
	},
	"coverage.lead": {
		LangEN: "Inspect the source of each gap before adding records. A PR link provides context without changing direct coverage.",
		LangZH: "先核对来源，再决定是否补充记录。PR 关联提供背景，直接覆盖率保持原始计数。",
	},
	"coverage.covered_count":   {LangEN: "covered commits", LangZH: "已覆盖 commit"},
	"coverage.uncovered_count": {LangEN: "uncovered commits", LangZH: "未覆盖 commit"},
	"coverage.recent_commits":  {LangEN: "Recent main-branch commits", LangZH: "main 近期 commit"},
	"coverage.window_prefix":   {LangEN: "Last", LangZH: "最近"},
	"coverage.window_suffix":   {LangEN: "commits scanned.", LangZH: "个 commit。"},
	"coverage.col_state":       {LangEN: "State", LangZH: "状态"},
	"coverage.col_commit":      {LangEN: "Commit", LangZH: "Commit"},
	"coverage.col_subject":     {LangEN: "Subject", LangZH: "标题"},
	"coverage.col_author":      {LangEN: "Author", LangZH: "作者"},
	"coverage.col_when":        {LangEN: "When", LangZH: "时间"},
	"coverage.rescue_heading":  {LangEN: "Review by source", LangZH: "按来源核查"},
	"coverage.rescue_lead": {
		LangEN: "Inspect merge ancestry and related records with",
		LangZH: "使用以下命令核对合并关系与关联记录",
	},

	"digest.eyebrow":  {LangEN: "Digest", LangZH: "周报"},
	"digest.headline": {LangEN: "Recent intent activity at a glance.", LangZH: "近期 intent 活动一览。"},
	"digest.lead": {
		LangEN: "Use mainline digest --since 14d / 30d on the CLI for wider windows.",
		LangZH: "命令行运行 mainline digest --since 14d / 30d 可以查看更长时间窗口。",
	},
	"digest.day_unit":         {LangEN: "days", LangZH: "天"},
	"digest.cli_hint_heading": {LangEN: "From the CLI", LangZH: "命令行入口"},
	"digest.cli_hint_lead": {
		LangEN: "Same data, different windows:",
		LangZH: "同样的数据，可以指定不同的时间窗口：",
	},

	"review.proposed_suffix":           {LangEN: "proposed", LangZH: "提案"},
	"review.no_proposed":               {LangEN: "No proposed intents waiting review.", LangZH: "无待审 intent。"},
	"review.oldest_waiting":            {LangEN: "oldest waiting", LangZH: "最久等待"},
	"review.waiting_over_12h":          {LangEN: "waiting >12h", LangZH: "等待 >12h"},
	"review.waiting_over_24h":          {LangEN: "waiting >24h", LangZH: "等待 >24h"},
	"review.waiting_over_48h_critical": {LangEN: "waiting >48h (critical)", LangZH: "等待 >48h (严重)"},

	"risk.intents_suffix":     {LangEN: "intents with constraints or risks", LangZH: "intent 带约束或风险"},
	"risk.proposed_suffix":    {LangEN: "constraint-bearing proposed", LangZH: "带约束的提案"},
	"risk.this_week_suffix":   {LangEN: "this week", LangZH: "本周"},
	"risk.heavy_files_suffix": {LangEN: "constraint-heavy file", LangZH: "约束密集文件"},
	"risk.missing_mitigation": {LangEN: "risks missing mitigation", LangZH: "风险缺少缓解方案"},

	"digest.this_week":            {LangEN: "This week", LangZH: "本周"},
	"digest.sealed":               {LangEN: "sealed", LangZH: "封存"},
	"digest.proposed":             {LangEN: "proposed", LangZH: "提案"},
	"digest.abandoned":            {LangEN: "abandoned", LangZH: "放弃"},
	"digest.superseded":           {LangEN: "superseded", LangZH: "被替代"},
	"digest.risk_bearing":         {LangEN: "with constraints/risks", LangZH: "带约束/风险"},
	"digest.important_decisions":  {LangEN: "Important decisions", LangZH: "重要决策"},
	"digest.risks_to_watch":       {LangEN: "Soft risks to watch", LangZH: "需关注的软风险"},
	"digest.abandoned_approaches": {LangEN: "Abandoned approaches", LangZH: "被放弃的方案"},
	"digest.files_heating_up":     {LangEN: "Files heating up", LangZH: "升温中的文件"},
	"digest.intents_this_window":  {LangEN: "intents this window", LangZH: "本窗口 intents"},

	"recent.heading":    {LangEN: "Recent intents", LangZH: "近期 intents"},
	"recent.col_id":     {LangEN: "ID", LangZH: "ID"},
	"recent.col_title":  {LangEN: "Title", LangZH: "标题"},
	"recent.col_status": {LangEN: "Status", LangZH: "状态"},
	"recent.col_actor":  {LangEN: "Actor", LangZH: "作者"},
	"recent.col_thread": {LangEN: "Thread", LangZH: "Thread"},
	"recent.col_sealed": {LangEN: "Sealed", LangZH: "封存"},
	"recent.col_files":  {LangEN: "Files", LangZH: "文件"},
	"recent.col_risks":  {LangEN: "Constraints", LangZH: "约束"},

	"toggle.aria": {LangEN: "Switch language", LangZH: "切换语言"},

	"notice.in_flight_singular": {LangEN: "open local intent still in flight", LangZH: "个本地 intent 仍在进行中"},
	"notice.in_flight_plural":   {LangEN: "open local intents still in flight", LangZH: "个本地 intents 仍在进行中"},
	"notice.view_in_flight":     {LangEN: "View in-flight work", LangZH: "查看进行中的工作"},

	"heatmap.heading": {LangEN: "Inherited constraints heatmap", LangZH: "继承约束热点"},
	"heatmap.lead": {
		LangEN: "Files with human-promoted constraints that future work must acknowledge. These are not automatic violation judgments — they flag files where reviewers should check whether inherited constraints were considered.",
		LangZH: "这些文件带有人明确提升的硬约束。「未确认约束触碰」表示最近有 intent 改到该文件，但没有明确说明已考虑这些约束。这不是自动判定违规，而是提醒 reviewer 重点检查。",
	},
	"heatmap.constraints":   {LangEN: "constraints", LangZH: "条约束"},
	"heatmap.high_severity": {LangEN: "high-severity", LangZH: "高严重度"},
	"heatmap.unack_recent":  {LangEN: "unacknowledged constraint touch", LangZH: "未确认约束触碰"},
	"heatmap.cta":           {LangEN: "Before editing this file", LangZH: "查看编辑前须知"},

	"lifecycle.abandonment":  {LangEN: "Abandonment", LangZH: "Abandonment 比例"},
	"lifecycle.supersession": {LangEN: "Supersession", LangZH: "Supersession 比例"},
	"lifecycle.queue_size":   {LangEN: "Review queue", LangZH: "待审队列"},
	"lifecycle.oldest":       {LangEN: "oldest", LangZH: "最久"},

	"recent.expand":       {LangEN: "Show full intent table", LangZH: "展开全部 intent 表格"},
	"sidebar.browse_all":  {LangEN: "Browse all intents", LangZH: "浏览全部 intent"},
	"intents.heading":     {LangEN: "All intents", LangZH: "全部 intent"},
	"intents.lead_suffix": {LangEN: "sealed intents in this view, newest first.", LangZH: "条已封存 intent，最新在前。"},
	"intents.empty":       {LangEN: "No intents recorded yet.", LangZH: "尚无 intent 记录。"},

	"digest.important_decisions_lead": {
		LangEN: "Recent intents that recorded a real decision with rationale.",
		LangZH: "最近留下了真实决策与理由的 intent。",
	},

	"intent.history_heading": {LangEN: "Intent history", LangZH: "Intent 历史"},

	"file.inherited_heading": {LangEN: "Inherited constraints for this file", LangZH: "本文件的继承约束"},
	"file.inherited_lead": {
		LangEN: "Human-promoted constraints that apply to this file. Read these before editing.",
		LangZH: "适用于该文件的人为提升约束。改这个文件前先看一遍。",
	},
	"file.inherited_empty": {LangEN: "No inherited constraints recorded for this file.", LangZH: "本文件暂无继承约束。"},

	"lifecycle.heading":      {LangEN: "Long-term lifecycle signals", LangZH: "长期生命周期信号"},
	"lifecycle.sealed_total": {LangEN: "sealed intents", LangZH: "已封存 intents"},
	"lifecycle.merged":       {LangEN: "merged", LangZH: "已合并"},
	"lifecycle.proposed":     {LangEN: "proposed", LangZH: "提案中"},
	"lifecycle.abandoned":    {LangEN: "abandoned", LangZH: "放弃"},
	"lifecycle.superseded":   {LangEN: "superseded", LangZH: "被替代"},
	"lifecycle.reverted":     {LangEN: "reverted", LangZH: "回滚"},
	"lifecycle.note": {
		LangEN: "Long-term trend, not current alert. Abandonment and supersession rates reflect rework / decision evolution — not per-person scores.",
		LangZH: "长期趋势，非当前告警。abandonment 和 supersession 比例反映返工/决策演化，不是个人评分。",
	},

	"intent.risks": {LangEN: "Soft risks", LangZH: "软风险"},

	"inherited.heading": {LangEN: "Inherited constraints considered", LangZH: "继承的硬约束"},
	"inherited.lead": {
		LangEN: "Human-promoted constraints whose files overlap with this intent. High-severity items must be acknowledged with acknowledged_constraints and explained in decisions, rejected_alternatives, or review_notes.",
		LangZH: "与本 intent 修改文件重叠的人为提升约束。高严重度项必须通过 acknowledged_constraints 确认，并在 decisions / rejected_alternatives / review_notes 中解释。",
	},
	"inherited.severity_unspecified": {LangEN: "unspecified", LangZH: "未标注"},
	"inherited.from":                 {LangEN: "from", LangZH: "来自"},
	"inherited.matched_by":           {LangEN: "matched by", LangZH: "命中"},
	"inherited.ack_via":              {LangEN: "acknowledged via", LangZH: "已通过"},
	"inherited.unack":                {LangEN: "not acknowledged", LangZH: "未确认"},

	"actor.heading": {LangEN: "Activity by actor", LangZH: "成员活动"},
	"actor.lead": {
		LangEN: "Distribution of in-flight and recently sealed work. Sorted alphabetically; not ranked.",
		LangZH: "进行中与近期封存工作的分布。按字母序排列，不是排行榜。",
	},
	"actor.in_review":          {LangEN: "in review", LangZH: "待审"},
	"actor.sealed_window":      {LangEN: "sealed this week", LangZH: "本周封存"},
	"actor.no_recent_activity": {LangEN: "no recent activity", LangZH: "本周无活动"},

	"hotfile.intents_singular":   {LangEN: "intent", LangZH: "intent"},
	"hotfile.intents_plural":     {LangEN: "intents", LangZH: "intents"},
	"hotfile.with_risk_singular": {LangEN: "with constraint", LangZH: "带约束"},
	"hotfile.with_risk_plural":   {LangEN: "with constraints", LangZH: "带约束"},

	// Open work, Review, Files, Risks, Graph — minimal chrome only.
	"open.heading":   {LangEN: "Open work", LangZH: "进行中工作"},
	"open.empty":     {LangEN: "No open intents on disk.", LangZH: "本地无进行中 intent。"},
	"review.heading": {LangEN: "Review queue", LangZH: "待审队列"},
	"files.heading":  {LangEN: "Files", LangZH: "文件"},
	"risks.heading":  {LangEN: "Constraints & risks needing review", LangZH: "需要 review 的约束与风险"},
	"graph.heading":  {LangEN: "Relationships", LangZH: "关系图"},

	// File briefing (§6)
	"briefing.heading":              {LangEN: "Before editing this file", LangZH: "编辑前须知"},
	"briefing.lead":                 {LangEN: "Read these before making changes to this file.", LangZH: "改这个文件前，先看看这些。"},
	"briefing.effective_decisions":  {LangEN: "Current effective decisions", LangZH: "当前有效决策"},
	"briefing.abandoned_approaches": {LangEN: "Abandoned approaches", LangZH: "已放弃方案"},
	"briefing.superseded_decisions": {LangEN: "Superseded decisions", LangZH: "已被取代的旧决策"},
	"briefing.recent_proposed":      {LangEN: "Recent proposed work", LangZH: "最近待审 work"},

	// Search (§7)
	"search.placeholder":      {LangEN: "Search commands, files, errors, PRs or decisions", LangZH: "搜索命令、文件、错误码、PR 或决策"},
	"search.no_results":       {LangEN: "No results found.", LangZH: "未找到结果。"},
	"search.group_intent":     {LangEN: "Intents", LangZH: "Intents"},
	"search.group_file":       {LangEN: "Files", LangZH: "文件"},
	"search.group_constraint": {LangEN: "Constraints", LangZH: "约束"},
}

// translate is the function `t` template helper resolves to. Falls
// back to the key itself when an entry is missing — that surfaces
// the missing translation in the rendered page rather than silently
// printing empty.
func translate(lang, key string) string {
	if entry, ok := translations[key]; ok {
		if val, ok := entry[lang]; ok && val != "" {
			return val
		}
		// Specific lang missing → English fallback.
		if val, ok := entry[LangEN]; ok && val != "" {
			return val
		}
	}
	return "[" + key + "]"
}

func systemArchitectureLabel(lang, label string) string {
	if lang == LangZH {
		if workflow, ok := strings.CutPrefix(label, "Receive Signal in "); ok {
			return workflow + " 接收 Signal"
		}
		switch label {
		case "go-cli":
			return "命令行入口"
		case "go-handler":
			return "命令处理"
		case "go-service":
			return "Go 服务"
		case "persistence":
			return "持久化"
		case "http-client":
			return "HTTP 客户端"
		case "http-server":
			return "HTTP 服务端"
		case "git-adapter":
			return "Git 适配器"
		case "constructs":
			return "创建"
		case "calls handler":
			return "调用入口"
		case "calls methods":
			return "调用方法"
		case "calls":
			return "调用"
		case "creates":
			return "创建"
		case "queries":
			return "查询"
		case "starts":
			return "启动"
		case "reads":
			return "读取"
		case "creates worker":
			return "创建执行器"
		case "closure accepted":
			return "关账请求获准"
		case "initializes":
			return "初始化"
		case "connects":
			return "连接"
		case "registers":
			return "注册"
		case "signals":
			return "发送 Signal"
		case "polls queue":
			return "轮询队列"
		case "sync / pin":
			return "同步 / 关联"
		case "writes links":
			return "写入关联"
		case "rebuilds view":
			return "重建视图"
		case "reads view":
			return "读取视图"
		case "creates worker in service process":
			return "在服务进程内创建 Worker"
		case "signals workflow via RPC":
			return "通过 RPC 提交 Signal"
		case "signals workflow via RPC with request ID":
			return "通过 RPC 提交带请求 ID 的 Signal"
		case "added":
			return "新增"
		case "removed":
			return "移除"
		case "Accept HTTP request":
			return "接收 HTTP 请求"
		case "Create close command":
			return "构造关账命令"
		case "Send Temporal Signal":
			return "发送 Temporal Signal"
		case "Freeze bill by recording closure":
			return "写入关账时间，冻结账单"
		case "encore-api":
			return "Encore HTTP API"
		case "temporal-client":
			return "Temporal 客户端"
		case "temporal-worker":
			return "Temporal Worker"
		case "temporal-workflow":
			return "Temporal Workflow"
		case "external-service":
			return "外部服务"
		case "initializes service client":
			return "初始化服务客户端"
		case "connects to Temporal":
			return "连接 Temporal"
		case "starts workflow":
			return "启动 Workflow"
		case "signals workflow":
			return "提交 Signal"
		case "queries workflow":
			return "查询 Workflow"
		case "reads workflow result":
			return "读取 Workflow 结果"
		case "configures a task queue worker":
			return "配置任务队列 Worker"
		case "polls task queue":
			return "轮询任务队列"
		case "registers workflow":
			return "注册 Workflow"
		}
	}
	return strings.ReplaceAll(label, "-", " ")
}
