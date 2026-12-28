# 提交訊息

採 [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/)，並遵守以下專案約定：

- 標題 `type(scope): subject`。`scope` 用主要模組，例如 `web`、`server`、`worker`，可省略。`subject` 用英文小寫動詞原形開頭，最多 50 字元，不加句點。
- 每筆都要有英文內文，說明動機、具體改動與使用影響，每行約 72 字元。
- 破壞相容性須先經核准，標題加 `!` 或加上 `BREAKING CHANGE:` 尾註，寫明受影響用法與遷移方式。
- Agent 提交的最後一行為 `Co-Authored-By:`，列出實際參與的模型，以 `, ` 分隔。

```text
feat(tests): confirm similar cases before authoring

Authors need to see existing coverage before starting a similar test.

Compare early requests with published test names, descriptions and
tags. Offer to edit the matching test or continue creating a new one.

Co-Authored-By: Muse Spark 1.3 Contributor, GPT-6.2-Sol
```
