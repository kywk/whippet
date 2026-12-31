// 檢查文件：相對連結與錨點、中英對應與開頭的語言連結、隨映像散布的授權檔。
// 用法：node scripts/check-docs.mjs
import { execFileSync } from 'node:child_process'
import { existsSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, normalize, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

process.chdir(join(dirname(fileURLToPath(import.meta.url)), '..'))

const files = execFileSync('git', ['ls-files', '-co', '--exclude-standard', '-z', '*.md'], { encoding: 'utf8' })
  .split('\0').filter(file => file && existsSync(file)).sort()
const problems = []
const report = (file, message) => problems.push(`${file}: ${message}`)

// 移除程式區塊與行內程式碼，避免把範例當成連結。
const prose = text => text.replace(/^([ \t]*)(`{3,}|~{3,})[^\n]*\n[\s\S]*?^[ \t]*\2[ \t]*$/gm, '')
const anchors = new Map()
function anchorsOf(file) {
  if (!anchors.has(file)) {
    const seen = new Map()
    const slugs = [...prose(readFileSync(file, 'utf8')).matchAll(/^#{1,6}[ \t]+(.+?)[ \t]*#*$/gm)].map(([, title]) => {
      const slug = title.replace(/\[([^\]]*)\]\([^)]*\)/g, '$1').toLowerCase()
        .replace(/[^\p{L}\p{M}\p{N}\p{Pc}\- ]/gu, '').replaceAll(' ', '-')
      const count = seen.get(slug) ?? 0
      seen.set(slug, count + 1)
      return count ? `${slug}-${count}` : slug
    })
    anchors.set(file, new Set(slugs))
  }
  return anchors.get(file)
}

let links = 0
for (const file of files) {
  const text = prose(readFileSync(file, 'utf8')).replace(/`[^`\n]*`/g, '')
  for (const [, target] of text.matchAll(/\]\(<?([^)\s>]+)>?(?:\s+"[^"]*")?\)/g)) {
    if (/^[a-z][a-z0-9+.-]*:/i.test(target)) continue
    links++
    const [path, anchor] = target.split('#')
    const resolved = path ? normalize(join(dirname(file), decodeURIComponent(path))) : file
    if (!existsSync(resolved)) report(file, `找不到 ${target}`)
    else if (anchor && resolved.endsWith('.md') && !anchorsOf(resolved).has(decodeURIComponent(anchor))) report(file, `找不到段落 ${target}`)
    else if (anchor === '') report(file, `空的錨點 ${target}`)
    // 有對應語言版本時，連到同一語言。開頭的語言連結除外。
    const other = counterpart(resolved)
    if (other && counterpart(file) !== resolved && isEnglish(file) !== isEnglish(resolved) && translated(file)) report(file, `應連到同語言版本 ${target}`)
  }
}

// 需求與進度追蹤只有中文，其中的 README.md 不需英文版。
function chineseOnly(file) { return /^docs\/(requirements|tracking)\//.test(file) }
function isEnglish(file) { return !chineseOnly(file) && (file.startsWith('docs/en/') || /(^|\/)README\.md$/.test(file)) }
function translated(file) { return counterpart(file) !== undefined }
function counterpart(file) {
  if (chineseOnly(file)) return undefined
  if (/(^|\/)README\.md$/.test(file)) return pick(file.replace(/\.md$/, '.zh-TW.md'))
  if (file.endsWith('README.zh-TW.md')) return pick(file.replace('.zh-TW.md', '.md'))
  if (file.startsWith('docs/en/')) return pick(file.slice('docs/en/'.length), `docs/${file.slice('docs/en/'.length)}`)
  return pick(`docs/en/${file.replace(/^docs\//, '')}`)
}
function pick(...candidates) { return candidates.find(path => existsSync(path) && statSync(path).isFile()) }

const han = /\p{Script=Han}/u
let pairs = 0
for (const file of files) {
  const english = isEnglish(file)
  const other = counterpart(file)
  if (!other) {
    if (english || file.endsWith('README.zh-TW.md')) report(file, '缺少另一語言的版本')
    continue
  }
  const target = relative(dirname(file), other)
  const line = english ? `English | [繁體中文](${target})` : `[English](${target}) | 繁體中文`
  const text = readFileSync(file, 'utf8')
  if (!text.split('\n').slice(0, 10).includes(line)) report(file, `開頭缺少語言連結：${line}`)
  if (!english) continue
  pairs++
  const headings = path => [...prose(readFileSync(path, 'utf8')).matchAll(/^(#{1,6}) /gm)].map(match => match[1].length).join('')
  if (headings(file) !== headings(other)) report(file, `標題層級與 ${other} 不同`)
  prose(text).split('\n').forEach((content, index) => {
    // 語言連結、指向中文標題的錨點，以及引號中的介面文字可含中文。
    const rest = content.replace(line, '').replace(/\]\([^)]*\)/g, ']').replace(/"[^"]*"/g, '')
    if (han.test(rest)) report(file, `英文版含中文：${content.trim().slice(0, 60)}（移除程式區塊後第 ${index + 1} 行）`)
  })
}

// Web 映像的建置範圍只有 apps/web，另附一份授權檔，內容須與根目錄相同。
for (const directory of ['apps/web']) {
  for (const name of ['LICENSE', 'NOTICE']) {
    const copy = join(directory, name)
    if (!existsSync(copy) || readFileSync(copy, 'utf8') !== readFileSync(name, 'utf8')) report(copy, `與根目錄的 ${name} 不同`)
  }
}

if (problems.length) {
  console.error(problems.join('\n'))
  process.exit(1)
}
console.log(`文件檢查通過：${files.length} 份文件、${pairs} 組中英對應、${links} 個連結`)
