'use strict';

const assert = require('node:assert/strict');

// The first row deliberately matches in every state. Compare the entire visible set.
async function checkSearch(page) {
  const input = page.getByRole('searchbox');
  const rows = page.getByRole('row');
  const all = ['A', 'B', 'C'];
  assert.deepEqual(await rows.allTextContents(), all, 'initial rows');
  await input.fill('A');
  assert.deepEqual(await rows.allTextContents(), ['A'], 'filter rows');
  await page.getByRole('button', { name: '清空' }).click();
  assert.equal(await input.inputValue(), '', 'clear input');
  assert.deepEqual(await rows.allTextContents(), all, 'restore rows');
}

async function verifySearch(browser) {
  const page = await browser.newPage();
  try {
    for (const mode of ['normal', 'ignored', 'stale']) {
      await page.setContent(`<input type="search"><button>清空</button>
        <table><tbody></tbody></table>
        <script>
        {
          const input = document.querySelector('input');
          function render() {
            document.querySelector('tbody').innerHTML = ['A','B','C']
              .filter(x => x.includes(input.value))
              .map(x => '<tr><td>'+x+'</td></tr>').join('');
          }
          render();
          input.oninput = () => { if ('${mode}' !== 'ignored') render(); };
          document.querySelector('button').onclick = () => {
            input.value = '';
            if ('${mode}' !== 'stale') render();
          };
        }
        </script>`);
      if (mode === 'normal') await checkSearch(page);
      else await assert.rejects(checkSearch(page), {
        code: 'ERR_ASSERTION', message: mode === 'ignored' ? /filter rows/ : /restore rows/,
      });
      console.log('search PASS', mode);
    }
  } finally {
    await page.close();
  }
}

module.exports = { checkSearch, verifySearch };
