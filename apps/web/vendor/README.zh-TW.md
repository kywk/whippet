# Gateway UI 套件

[English](README.md) | 繁體中文

`@agent-gateway/ui` 以 `package-lock.json` 鎖定本目錄內的 npm 套件檔。Whippet 的 `npm ci` 與 Web Dockerfile 使用這份套件，即使 Agent Gateway 已拆分為獨立 repo，仍可從 `apps/web` 建置。

升級時由 Gateway UI 專案產出新版本的 `npm pack` 套件檔，放入此目錄並執行 `npm install --save-exact ./vendor/<新套件檔>`。一起提交新套件檔、`package.json` 與 `package-lock.json`。
