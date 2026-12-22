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
