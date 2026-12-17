package run

import "testing"

func TestDerivePlaywrightExpectations(t *testing.T) {
	good := `import { test, expect } from '@playwright/test';
// expect(ignored) in a comment
test('cart total', async ({ page }) => {
  await page.goto('/');
  await expect(page.getByText('expect(x)')).toBeVisible();
  await expect.soft(page.locator('#t')).toHaveText('1');
});
test("second", async ({ page }) => { await expect(page).toHaveURL(/x/); });`
	tests, ok := derivePlaywright(good, nil)
	if !ok || len(tests) != 2 || len(tests[0].Assertions) != 2 || tests[1].ID != "t2" || len(tests[1].Assertions) != 1 {
		t.Fatalf("%v %+v", ok, tests)
	}
	for name, src := range map[string]string{
		"describe":      `test.describe('a', () => { test('x', async () => { await expect(1).toBe(1); }); });`,
		"loop":          `test('x', async () => { for (const a of [1]) { await expect(a).toBe(1); } });`,
		"branch":        `test('x', async () => { if (1) { await expect(1).toBe(1); } });`,
		"ternary":       `test('x', async () => { await expect(a ? 1 : 2).toBe(1); });`,
		"skip":          `test.skip('x', async () => { await expect(1).toBe(1); });`,
		"hook":          `test.beforeEach(async () => { await expect(1).toBe(1); }); test('x', async () => { await expect(1).toBe(1); });`,
		"no expect":     `test('x', async ({page}) => { await page.goto('/'); });`,
		"dynamic title": "test(`x${1}`, async () => { await expect(1).toBe(1); });",
		"helper":        `function h() { return expect(1).toBe(1); } test('x', async () => { await expect(1).toBe(1); });`,
		"outside":       `await expect(1).toBe(1); test('x', async () => { await expect(1).toBe(1); });`,
		"no test":       `const a = 1;`,
		"only":          `test.only('x', async () => { await expect(1).toBe(1); });`,
	} {
		if _, ok := derivePlaywright(src, nil); ok {
			t.Errorf("%s must not be independently comparable", name)
		}
	}
	if _, ok := derivePlaywright(good, []string{"export const x = () => expect(1)"}); ok {
		t.Error("expects in lib modules are not countable")
	}
	if k, tests, ind := DeriveExpected(good, []byte(`[{"path":"tests/test.spec.ts","content":"x","origin":"manual"},{"path":"lib/a.ts","content":"export const a=1","origin":"manual"}]`)); k != "playwright" || !ind || len(tests) != 2 {
		t.Fatal(k, ind, tests)
	}
	if k, _, ind := DeriveExpected(`{"steps":[{"op":"expectVisible","id":"x","selector":"#a"}]}`, nil); k != "plan" || !ind {
		t.Fatal("plan scripts keep their derivation")
	}
}
