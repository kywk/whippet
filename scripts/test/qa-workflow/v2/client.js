const get = selector => document.querySelector(selector);
const search = get('[type=search]');
if (search) {
  search.oninput = () => {
    for (const item of document.querySelectorAll('article')) {
      item.hidden = !item.querySelector('h2').textContent.includes(search.value.trim());
    }
    get('#empty').hidden = !!get('article:not([hidden])');
  };
  get('#clear').onclick = () => {
    search.value = '';
    search.oninput();
  };

  let count = 0;
  const key = crypto.randomUUID();
  function update(next) {
    count = Math.max(0, next);
    for (const button of document.querySelectorAll('section button')) button.disabled = !count;
    get('[data-testid=quantity]').textContent = count;
    const price = count === 2 ? get('section').dataset.pairPrice : count * 60;
    get('[data-testid=total]').textContent = 'NT$' + price;
    get('#checkout').hidden = !count;
    get('#checkout').href = '/checkout?key=' + key + '&quantity=' + count;
    navigator.sendBeacon('/action', String(count));
  }
  get('article button').onclick = get('#more').onclick = () => update(count + 1);
  get('#less').onclick = () => update(count - 1);
  get('#remove').onclick = () => update(0);
}

const marker = get('#marker');
if (marker) {
  get('form').oninput = () => { marker.hidden = false; };
}

const submit = get('#submit');
if (submit) {
  submit.onclick = async () => {
    submit.disabled = true;
    const status = get('[role=status]');
    status.textContent = '訂單待確認，請重新整理查詢';
    try {
      const response = await fetch('/orders' + location.search, { method: 'POST' });
      if (response.ok) status.textContent = '訂單成立 ' + await response.text();
    } catch {
      // The write may have succeeded. Reload only reads the receipt.
    }
  };
}

window.onpageshow = event => {
  if (event.persisted) location.reload();
};
