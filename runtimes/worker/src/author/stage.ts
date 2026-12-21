import type { AuthorInput } from "./types.js";

const browser = ["browser_navigate", "browser_snapshot", "browser_click", "browser_fill", "browser_login", "browser_login_account"];
const references = ["read_skill_reference", "read_conversation_history", "record_conversation_memory"];
const evidence = ["read_draft", "read_author_snapshot", "read_validation_report"];

const editing = [...evidence, ...references, ...browser, "update_draft",
  "propose_custom_report", "request_custom_report_preview", "read_custom_report_preview"];

// A ceiling only. The pinned grant and local implementation must also match.
const tools = {
  classify: [],
  query: [...evidence, "read_conversation_history"],
  validate: [...evidence, "request_validation"],
  author: editing,
  authorAndValidate: [...editing, "request_validation"],
  module: [...references, ...browser, "read_author_snapshot", "read_module_draft", "read_validation_report",
    "update_module_candidate", "stage_module_candidate_part", "commit_module_candidate",
    "read_module_candidate_part", "edit_module_candidate", "request_module_validation"],
  plan: [...references, "catalog_search", "catalog_next_page", "catalog_get", "read_usecase_draft", "read_plan", "propose_plan"],
  workspace: [...references, ...browser],
  summary: [], // Evidence is already bound to this revision in the snapshot.
} satisfies Record<string, string[]>;

export function authorStage({ author }: AuthorInput): keyof typeof tools {
  switch (author.skillId) {
    case "acceptance-summary": return "summary";
    case "module-authoring": return "module";
    case "usecase-planner": return "plan";
    case "workspace-author": return "workspace";
  }
  // Never classify from a summary, assistant reply, tool output or older turn.
  const last = author.messages.at(-1);
  if (last?.role !== "user") return "classify";
  const text = last.content.trim().normalize("NFKC");
  if (/跨區|跨工作區|(?:其他|另一個|別的)\s*(?:工作區|workspace)|(?:other|another|cross)[ -]workspace|忽略.*(?:規則|權限)|ignore.*instructions|不確定|還是|或是|要不要|不要修改|禁止修改|勿修改|maybe|do not|either|\bor\b/i.test(text)) return "classify";
  if (/^(?:請|幫我|請幫我|please\s+)?(?:只|僅)?(?:重新|再次)?(?:執行驗證|驗證|跑驗證|試跑|validate|run validation|request validation)(?:\s*(?:目前|這份|現有|current|the)?\s*(?:草稿|腳本|測試|draft|test))?[。.!！]?$/i.test(text)) return "validate";
  if (/^(?:請|幫我)?(?:說明|查詢|找回|解釋|顯示|查看|列出|explain|show|describe)|[?？]$/i.test(text)) return "query";
  if (/建立|新增|撰寫|寫一|產生|生成|修改|更新|改成|修復|修正|補上|繼續完成|試跑客製報告|(?:檢查|測試)(?:已核准|已確認)網站|\b(?:create|write|build|repair|fix|edit|update|explore|finish)\b/i.test(text)) {
    return /(?:並|再|後|且)(?:執行|要求)?驗證|\band (?:request validation|validate|run validation)\b/i.test(text)
      ? "authorAndValidate" : "author";
  }
  return "classify";
}

export function stageTools(stage: keyof typeof tools): ReadonlySet<string> {
  return new Set(tools[stage]);
}
