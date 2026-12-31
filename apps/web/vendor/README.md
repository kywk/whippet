# Gateway UI package

English | [繁體中文](README.zh-TW.md)

`package-lock.json` pins `@agent-gateway/ui` to the npm package file in this directory. The Whippet `npm ci` and the Web Dockerfile use this copy, so `apps/web` can still be built although Agent Gateway is now a separate repo.

To upgrade, produce a new `npm pack` file in the Gateway UI project, put it in this directory and run `npm install --save-exact ./vendor/<new package file>`. Commit the new package file, `package.json` and `package-lock.json` together.
