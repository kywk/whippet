import { createRequire } from "node:module";
import { readdir, symlink, writeFile } from "node:fs/promises";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { writeRunFiles, type RunFile } from "./bundle.js";
import { installModuleABI, type ModuleABI } from "./module-abi.js";
import { disabledReportStepModule, type CustomReportSettings } from "./custom-report-protocol.js";
import { fixtureBridge } from "./live/fixture-bridge.js";
import type { RetestTarget } from "./deployment-retest.js";
import type { WorkspaceConfig } from "./workspace-context.js";

const require = createRequire(import.meta.url);

export interface PlaywrightTaskOptions {
  taskDir: string;
  input: { runId: string; attemptId: string; script: string; files?: RunFile[]; moduleAbi?: ModuleABI; timeoutMs: number; retest?: RetestTarget; customReport?: CustomReportSettings };
  scope: WorkspaceConfig;
  networkIsolated: boolean;
  proxy: { server: string };
  grantAccess(path: string): Promise<void>;
  reportSocket: string;
  /** Additional Playwright reporters (the Bridge adds its per-test evidence reporter here). */
  extraReporters?: [string, unknown][];
}

export interface PlaywrightTask {
  packageDir: string; configPath: string; summaryPath: string; htmlDir: string; resultsPath: string; playwrightOutput: string;
}

/**
 * Writes the sealed bundle, the scope-enforcing fixture bridge and the Playwright config into a fresh task
 * directory. Shared by the container Worker and the Agent Bridge so both run a bundle the same way.
 */
export async function writePlaywrightTask(o: PlaywrightTaskOptions): Promise<PlaywrightTask> {
  const { taskDir, input } = o;
  const packageDir = dirname(require.resolve("@playwright/test/package.json"));
  // Keep the generated spec isolated while making its @playwright/test import
  // resolvable. /work is a bind mount, outside the image's node_modules tree.
  await symlink(resolve(packageDir, "../.."), join(taskDir, "node_modules"), "dir");
  await writeFile(join(taskDir, "package.json"), '{"type":"commonjs"}\n', "utf8");
  if (input.files) await writeRunFiles(taskDir, input.files);
  else await writeFile(join(taskDir, "run.spec.ts"), input.script, "utf8");
  if (input.moduleAbi) await installModuleABI(taskDir, input.moduleAbi);
  if (input.files && o.networkIsolated) {
    for (const directory of ["tests", "lib"]) {
      const root = join(taskDir, directory);
      for (const file of await readdir(root).catch(error => {
        if (error.code === "ENOENT") return [];
        throw error;
      })) await o.grantAccess(join(root, file));
    }
  }
  const bridgePath = join(taskDir, "live-fixture.cjs");
  await writeFile(bridgePath, fixtureBridge(new URL("./live/observer.js", import.meta.url).href, {
    scopeURL: new URL("./author/scope.js", import.meta.url).href,
    scope: o.scope,
    privacyURL: new URL("./login/privacy.js", import.meta.url).href,
    jpegOnly: o.networkIsolated,
  }), "utf8");
  const loginShim=join(taskDir,'login.cjs');await writeFile(loginShim,`const helper=()=>import(${JSON.stringify(new URL('./login/helper.js',import.meta.url).href)});\nexports.loginAs=async(...args)=>(await helper()).loginAs(...args);\nexports.loginAsAccount=async(...args)=>(await helper()).loginAsAccount(...args);\n`,'utf8');
  const reportShim = join(taskDir, "report.cjs");
  const reportSocket = o.reportSocket;
  await writeFile(reportShim, input.customReport ? `
const step = import(${JSON.stringify(new URL("./custom-report-capture.js", import.meta.url).href)})
  .then(api => api.createReportStep(${JSON.stringify(reportSocket)}, ${JSON.stringify(input.customReport)})).catch(() => undefined);
exports.reportStep = async (page, id, action) => {
  const run = await step;
  return run ? run(page, id, action) : action();
};
` : disabledReportStepModule, "utf8");
  const tsconfigPath = join(taskDir, "tsconfig.json");
  await writeFile(tsconfigPath, JSON.stringify({ compilerOptions: { baseUrl: taskDir, paths: { "@playwright/test": [bridgePath],"whippet/login":[loginShim],"whippet/report":[reportShim], ...(input.files ? { "@lib/*": ["lib/*"] } : {}) } } }), "utf8");
  const summaryPath = join(taskDir, "runtime-summary.json");
  const htmlDir = join(taskDir, "html");
  const resultsPath = join(taskDir, "results.json");
  const playwrightOutput = join(taskDir, "test-results");
  const reporterPath = fileURLToPath(new URL("./reporter.js", import.meta.url));
  const baseURL = o.scope.defaultTestUrl || undefined;
  const config = {
    tsconfig: tsconfigPath,
    testDir: taskDir,
    testMatch: input.files ? "tests/test.spec.ts" : "run.spec.ts",
    outputDir: playwrightOutput,
    workers: 1,
    fullyParallel: false,
    retries: 0,
    forbidOnly: true,
    timeout: input.timeoutMs,
    globalTimeout: input.timeoutMs,
    reporter: [
      [reporterPath, { summaryPath, retest: !!input.retest }],
      ["html", { outputFolder: htmlDir, open: "never", attachmentsBaseURL: "data/", noCopyPrompt: true }],
      ["json", { outputFile: resultsPath }],
      ...(o.extraReporters ?? []),
    ],
    projects: [{ name: "chromium", use: {
      browserName: "chromium", headless: true, proxy: o.proxy,
      ...(process.env.WHIPPET_BROWSER_EXECUTABLE_PATH ? { launchOptions: { executablePath: process.env.WHIPPET_BROWSER_EXECUTABLE_PATH } } : {}),
      trace: "retain-on-failure", screenshot: "only-on-failure", video: "off",
      ...(baseURL ? { baseURL } : {}),
    } }],
  };
  const configPath = join(taskDir, "playwright.config.cjs");
  await writeFile(configPath, `module.exports = ${JSON.stringify(config, null, 2)};\n`, "utf8");
  return { packageDir, configPath, summaryPath, htmlDir, resultsPath, playwrightOutput };
}
