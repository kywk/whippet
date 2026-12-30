import { fileURLToPath } from 'node:url';
import { build } from 'vite';

// Resolve transitive TypeScript imports with the same bundler as the Web app.
export async function loadModule(entry) {
  const result = await build({
    configFile: false,
    logLevel: 'error',
    build: {
      write: false,
      minify: false,
      lib: { entry: fileURLToPath(new URL(entry, import.meta.url)), formats: ['es'] },
      rollupOptions: {
        onwarn(warning, warn) {
          if (warning.code === 'CIRCULAR_DEPENDENCY') throw new Error(warning.message);
          warn(warning);
        },
      },
    },
  });
  const [{ output: [chunk] }] = Array.isArray(result) ? result : [result];
  return import(`data:text/javascript;base64,${Buffer.from(chunk.code).toString('base64')}`);
}

// Bundle fixture source for a <script> tag, using the same bundler as the Web app.
export async function bundleFixture(contents) {
  const entry = fileURLToPath(new URL('./fixture-entry.js', import.meta.url));
  const result = await build({
    configFile: false,
    logLevel: 'error',
    define: { 'process.env.NODE_ENV': '"development"' },
    plugins: [{
      name: 'fixture-entry',
      resolveId: id => id === entry ? id : undefined,
      load: id => id === entry ? contents : undefined,
    }],
    build: { write: false, minify: false, lib: { entry, formats: ['iife'], name: 'fixtureBundle' } },
  });
  const [{ output: [chunk] }] = Array.isArray(result) ? result : [result];
  return chunk.code;
}
