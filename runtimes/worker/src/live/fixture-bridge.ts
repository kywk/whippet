// Generated outside the saved spec: path mapping intercepts only its import.
// The bridge uses playwright/test to avoid recursively resolving its own alias.
export function fixtureBridge(observerURL: string,options?:{scopeURL:string;scope:unknown;privacyURL:string;navigationObservationPath?:string;jpegOnly?:boolean}): string {
  const scope=options?.scope;
  const navigationPath=options?.navigationObservationPath;
  return `const api = require('playwright/test');
const test = api.test.extend({
page: async ({page}, use, info) => {
  let denied = false;
  const observe = response => { if ([401,403].includes(response.status())) denied = true; };
  page.on('response', observe);
  try { await use(page); } finally {
    page.off('response', observe);
    if (info.errors.length === 1 && !page.isClosed()) {
      const message = info.errors[0].message || '';
      const match = /waiting for locator\\('([a-z]{1,20})\\[data-testid=([a-zA-Z_][\\w-]{0,63})\\]'\\)/.exec(message);
      if (match && !denied && /locator\\.click: Timeout/.test(message)) {
        try {
          const tag = await page.locator('[data-testid='+match[2]+']').evaluateAll(nodes =>
            nodes.length === 1 ? nodes[0].localName : null);
          if (tag && tag !== match[1] && /^[a-z]{1,20}$/.test(tag))
            await info.attach('whippet-selector', {body: Buffer.from(['selector',match[1],tag,match[2]].join(' ')),contentType:'text/plain'});
        } catch { /* No positive evidence, no repair. */ }
      }
    }
  }
},
browser: [async ({browser}, use) => {
  let live;
  try { const {LiveObserver} = await import(${JSON.stringify(observerURL)}); live = new LiveObserver(undefined,{jpegOnly:${options?.jpegOnly === true}}); live.observeBrowser(browser); } catch {}
  let privacy,restore,observedPage=false,navigated=false;
  ${options?`if(live){const {installLoginPrivacy}=await import(${JSON.stringify(options.privacyURL)});privacy=installLoginPrivacy(browser,live);}
  ${scope?`const {AIOriginGate,installAIOriginGate}=await import(${JSON.stringify(options.scopeURL)});`:''}`:''}
  ${scope||navigationPath?`const original=browser.newContext;
  browser.newContext=async(...args)=>{
    const context=await original.call(browser,${scope?`{...args[0],serviceWorkers:'block'}`:`...args`});
    ${scope?`await installAIOriginGate(context,new AIOriginGate(${JSON.stringify(scope)}));`:''}
    ${navigationPath?`context.on('page',page=>{observedPage=true;page.on('framenavigated',frame=>{try{if(frame===page.mainFrame())navigated=true;}catch{}});});`:''}
    return context;
  };
  restore=()=>{browser.newContext=original;};`:''}
  try { await use(browser); } finally {
    ${navigationPath?`if(observedPage){try{require('node:fs').writeFileSync(${JSON.stringify(navigationPath)},JSON.stringify({mainFrameNavigation:navigated?'OBSERVED':'NOT_OBSERVED'}),{flag:'wx',mode:0o600});}catch{}}`:''}
    if(restore)restore();if(privacy)privacy.close();if (live) await live.close().catch(() => {});
  }
}, {scope: 'worker'}]});
for (const [key, value] of Object.entries(api)) if (!(key in test)) test[key] = value;
test.test = test; test.default = test;
module.exports = test;\n`;
}
