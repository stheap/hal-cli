// Local build only: page + server bundle, no login, nothing sent anywhere.
import fs from 'fs';
const [dir, out] = process.argv.slice(2);
const D = `${process.env.PREFIX}/lib/node_modules/castle-web-cli/dist`;
const { bundleProject } = await import(`${D}/bundle.js`);
const { buildServerBundle } = await import(`${D}/serverBundle.js`);
const { resolveServerConfig, serverBundleConfig } = await import(`${D}/castleJson.js`);
const page = await bundleProject(dir);
const html = typeof page === 'string' ? page : (page.html ?? page.bundle ?? page.code);
if (typeof html !== 'string') throw new Error('no page output: ' + Object.keys(page));
const server = await buildServerBundle(dir);
if (!server) throw new Error('no server entry in ' + dir);
fs.writeFileSync(`${out}/index.html`, html);
fs.writeFileSync(`${out}/server.js`, server.code);
fs.writeFileSync(`${out}/config.json`, JSON.stringify(serverBundleConfig(resolveServerConfig(dir))));
