export type DiffKind = 'same' | 'add' | 'del';
export interface DiffLine { kind: DiffKind; text: string; before?: number; after?: number }
export type DiffItem = DiffLine | { kind: 'skip'; count: number };

/** 逐行 LCS 差異；超過上限時回傳 undefined，由畫面改用前後兩欄對照。 */
export function diffLines(before: string, after: string, limit = 360_000): DiffLine[] | undefined {
  const a = before.split('\n');
  const b = after.split('\n');
  // Edits often touch just one block of a long script. Only the changed
  // middle needs the quadratic LCS table. Keep a separate output bound so
  // inserting many blank lines cannot create an unbounded expanded diff.
  if (a.length + b.length > 20_000) return undefined;
  let prefix = 0;
  while (prefix < a.length && prefix < b.length && a[prefix] === b[prefix]) prefix++;
  let endA = a.length;
  let endB = b.length;
  while (endA > prefix && endB > prefix && a[endA - 1] === b[endB - 1]) { endA--; endB--; }

  const height = endA - prefix;
  const width = endB - prefix;
  if (height * width > limit) return undefined;
  const stride = width + 1;
  const table = new Uint32Array((height + 1) * stride);
  for (let i = height - 1; i >= 0; i--) {
    for (let j = width - 1; j >= 0; j--) {
      const cell = i * stride + j;
      table[cell] = a[prefix + i] === b[prefix + j]
        ? table[cell + stride + 1] + 1 : Math.max(table[cell + stride], table[cell + 1]);
    }
  }

  const lines: DiffLine[] = [];
  let i = 0; let j = 0;
  function same() {
    lines.push({ kind: 'same', text: a[i], before: i + 1, after: j + 1 });
    i++; j++;
  }
  while (i < prefix) same();
  while (i < endA || j < endB) {
    const cell = (i - prefix) * stride + j - prefix;
    if (i < endA && j < endB && a[i] === b[j]) same();
    else if (j === endB || (i < endA && table[cell + stride] >= table[cell + 1])) {
      lines.push({ kind: 'del', text: a[i], before: i + 1 });
      i++;
    } else {
      lines.push({ kind: 'add', text: b[j], after: j + 1 });
      j++;
    }
  }
  while (i < a.length) same();
  return lines;
}

/** 只保留變更行與前後各 context 行，其餘折疊成「略過 N 行」。 */
export function collapseDiff(lines: DiffLine[], context = 2): DiffItem[] {
  const keep = new Array<boolean>(lines.length).fill(false);
  lines.forEach((line, index) => {
    if (line.kind === 'same') return;
    for (let k = Math.max(0, index - context); k <= Math.min(lines.length - 1, index + context); k++) keep[k] = true;
  });
  const items: DiffItem[] = [];
  let skipped = 0;
  lines.forEach((line, index) => {
    if (keep[index]) { if (skipped) { items.push({ kind: 'skip', count: skipped }); skipped = 0; } items.push(line); }
    else skipped++;
  });
  if (skipped) items.push({ kind: 'skip', count: skipped });
  return items;
}

export function diffStat(lines: DiffLine[]): { added: number; removed: number } {
  return { added: lines.filter((line) => line.kind === 'add').length, removed: lines.filter((line) => line.kind === 'del').length };
}
