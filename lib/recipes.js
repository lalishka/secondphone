import {existsSync, readdirSync, readFileSync} from 'node:fs';

/** @typedef {{name:string,file:string,path:string,description:string,args:Record<string,{type:string,required:boolean,description:string}>,verified?:boolean,verification_note?:string,version?:number,default_enabled?:boolean,built_in?:boolean,replaces?:string[],tested_with:null|{app_version:string,android:string,device:string,date:string},timing_ms:null|{median:number,n:number}}} Recipe */

/** Check one folder's manifest. @param {any} manifest @param {string} folder @returns {Recipe[]} */
export function validateManifest(manifest, folder) {
  const bad = (name, field) => new Error('recipes/' + folder + '/manifest.json: ' + name + ' has an invalid ' + field + '.');
  if (!Array.isArray(manifest?.recipes) || !manifest.recipes.length) throw new Error('recipes/' + folder + '/manifest.json must list its recipes.');
  const text = v => typeof v === 'string' && v.trim().length > 0;
  return manifest.recipes.map(r => {
    const name = text(r?.name) ? r.name : 'a recipe';
    if (!text(r?.name) || !/^[a-z0-9][a-z0-9_-]{0,63}$/.test(r.name)) throw bad(name, 'name');
    if (!text(r.file) || !/^[a-z0-9_]+\.js$/.test(r.file)) throw bad(name, 'file');
    if (!text(r.description)) throw bad(name, 'description');
    if (typeof r.args !== 'object' || r.args === null || Object.entries(r.args).some(([key, a]) => !/^[a-z_]+$/.test(key) ||
        !['string', 'integer', 'number', 'boolean'].includes(a?.type) || typeof a.required !== 'boolean' || !text(a.description))) throw bad(name, 'args');
    const t = r.tested_with ?? null, m = r.timing_ms ?? null;
    const tested = t && text(t.app_version) && text(t.android) && text(t.device) && /^\d{4}-\d{2}-\d{2}$/.test(t.date ?? '');
    const timed = m && Number.isFinite(m.median) && m.median > 0 && Number.isInteger(m.n) && m.n >= 1;
    if (r.verified !== undefined && typeof r.verified !== 'boolean') throw bad(name, 'verified');
    // A script file may only claim verified with the device it ran on and a measured time.
    if (r.verified ? !tested : t !== null && !tested) throw bad(name, 'tested_with');
    if (r.verified ? !timed : m !== null && !timed) throw bad(name, 'timing_ms');
    if (r.verification_note !== undefined && !text(r.verification_note)) throw bad(name, 'verification_note');
    if (r.version !== undefined && (!Number.isInteger(r.version) || r.version < 1)) throw bad(name, 'version');
    if (r.default_enabled !== undefined && typeof r.default_enabled !== 'boolean') throw bad(name, 'default_enabled');
    if (r.built_in !== undefined && typeof r.built_in !== 'boolean') throw bad(name, 'built_in');
    if (r.replaces !== undefined && (!Array.isArray(r.replaces) || r.replaces.some(h => !/^[0-9a-f]{64}$/.test(h)))) throw bad(name, 'replaces');
    return {name: r.name, file: r.file, path: 'recipes/' + folder + '/' + r.file, description: r.description, args: r.args,
      tested_with: t, timing_ms: m,
      ...(r.verified !== undefined ? {verified: r.verified} : {}),
      ...(r.verification_note !== undefined ? {verification_note: r.verification_note} : {}),
      ...(r.version !== undefined ? {version: r.version} : {}),
      ...(r.default_enabled !== undefined ? {default_enabled: r.default_enabled} : {}),
      ...(r.built_in ? {built_in: true} : {}),
      ...(r.replaces !== undefined ? {replaces: r.replaces} : {})};
  });
}

/** Every recipe shipped in this package, read from the folder manifests. @param {URL} [root] @returns {Recipe[]} */
export function loadRecipes(root = new URL('../recipes/', import.meta.url)) {
  const recipes = [];
  for (const entry of readdirSync(root, {withFileTypes: true})) {
    if (!entry.isDirectory() || entry.name.startsWith('_')) continue;
    const file = new URL(entry.name + '/manifest.json', root);
    if (!existsSync(file)) continue;
    for (const recipe of validateManifest(JSON.parse(readFileSync(file, 'utf8')), entry.name)) {
      if (!existsSync(new URL(entry.name + '/' + recipe.file, root))) throw new Error(recipe.path + ' is listed in its manifest but missing.');
      recipes.push(recipe);
    }
  }
  return recipes.sort((a, b) => a.name.localeCompare(b.name));
}
