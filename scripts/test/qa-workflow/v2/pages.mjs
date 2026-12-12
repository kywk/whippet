export const products = [
  ['orange', '柳橙氣泡飲', 60],
  ['lemon', '檸檬氣泡飲', 50],
  ['tea', '晴日紅茶', 40],
];

export function shop({ moved, wrongPrice }) {
  const add = moved
    ? '<div><button data-testid="basket-add"><span>加入購物車</span></button></div>'
    : '<button data-testid="add">加入購物車</button>';
  return `<label>搜尋商品 <input type="search"></label><button id="clear">清除搜尋</button>
    <p id="empty" hidden>查無結果</p>
    ${products.map(([id, name, price]) => `<article data-product-id="${id}">
      <h2>${name}</h2>每罐 NT$${price} ${id === 'orange' ? add : ''}</article>`).join('')}
    <section data-pair-price="${wrongPrice ? 100 : 120}"><h2>購物車</h2>
      <p>數量 <output data-testid="quantity">0</output> 罐</p>
      <button id="more" disabled>增加一罐</button>
      <button id="less" disabled>減少一罐</button>
      <button id="remove" disabled>清空購物車</button>
      <p>合計 <output data-testid="total">NT$0</output></p>
      <a id="checkout" hidden>前往合成結帳</a>
    </section>`;
}

export const login = `<h2>會員登入</h2>
  <form action="/login" method="post" autocomplete="off">
    <div hidden id="marker" style="background:#ff00ff;width:160px;height:48px">合成標記 A2</div>
    <label>帳號 <input name="account" required></label>
    <label>密碼 <input name="password" type="password" required></label>
    <button>登入</button>
  </form>`;

export const member = `<h2>會員中心</h2><p>歡迎，晴日測試會員</p>
  <form action="/logout" method="post"><button>登出</button></form>`;

export function survey(errors = []) {
  return `<h2>試飲登記</h2><form action="/survey" method="post" novalidate>
    <label>試飲代號 <input name="code" required placeholder="SUN-01"></label>
    <p role="alert">${errors[0] ?? ''}</p>
    <label>場次 <input name="slot" required placeholder="上午"></label>
    <p role="alert">${errors[1] ?? ''}</p>
    <button>送出登記</button></form>`;
}

export function checkout(quantity, order) {
  return `<h2>合成結帳</h2><p>柳橙氣泡飲 ${quantity} 罐，合計 NT$${quantity * 60}</p>
    ${order ? '<p role="status">訂單成立 ' + order.id + '</p>'
    : '<button id="submit">送出訂單</button><p role="status"></p>'}`;
}

export function page(content) {
  return `<!doctype html><html lang="zh-Hant"><meta charset="utf-8">
    <title>晴日小舖</title><h1>晴日小舖</h1>
    <nav><a href="/">商品</a> <a href="/login">會員登入</a>
    <a href="/member">會員中心</a> <a href="/survey">試飲登記</a></nav>
    ${content}<script src="/client.js"></script></html>`;
}
