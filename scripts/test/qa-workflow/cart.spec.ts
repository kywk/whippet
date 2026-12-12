import { test, expect } from '@playwright/test';

test('晴日小舖・柳橙氣泡飲', async ({ page }) => {
  const steps = __STEPS__;
  await page.goto('__ORIGIN__');
  for (const [index, step] of steps.entries()) {
    if (index) await page.getByRole('button', { name: step.action, exact: true }).click();
    for (const [field, label] of [['quantity', '數量'], ['total', '合計']] as const) {
      const actual = await page.getByTestId(field).innerText();
      await test.step(`${step.action}・${label} 預期 ${step[field]}，實際 ${actual}`, async () => {
        expect(actual).toBe(step[field]);
      });
    }
  }
});
