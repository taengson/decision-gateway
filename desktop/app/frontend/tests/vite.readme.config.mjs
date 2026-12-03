import {defineConfig} from 'vite';
import {fileURLToPath} from 'node:url';
export default defineConfig({
 resolve:{alias:{'@wailsio/runtime':fileURLToPath(new URL('./readme-runtime-mock.ts',import.meta.url))}},
 server:{host:'127.0.0.1',port:5185,strictPort:true}
});
