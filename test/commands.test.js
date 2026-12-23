import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';

test('the four skills exist, are named after their folders, and are shipped in the package', () => {
  const pkg=JSON.parse(readFileSync('package.json','utf8'));
  assert.ok(pkg.files.includes('skills/'));
  for (const name of ['secondphone-setup','secondphone-connect','secondphone-uninstall','secondphone-relay']) {
    const text=readFileSync('skills/'+name+'/SKILL.md','utf8');
    assert.match(text,new RegExp('^---\\nname: '+name+'\\ndescription: Use when '));
    assert.ok(readFileSync('SKILL.md','utf8').includes('skills/'+name+'/SKILL.md'));
  }
});
