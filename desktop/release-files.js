const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const assert = require('node:assert/strict');

function verifyUpdate(version, manifest, bytes) {
  const installer = 'Hearth-Setup-' + version + '.exe';
  const digest = crypto.createHash('sha512').update(bytes).digest('base64');
  assert.equal(manifest.version, version);
  assert.equal(manifest.path, installer);
  assert.equal(manifest.sha512, digest);
  const file = manifest.files.find(f => f.url === installer);
  assert.equal(file?.size, bytes.length);
  assert.equal(file.sha512, digest);
}

if (require.main === module) {
  const { load } = require('js-yaml');
  const version = require('./package.json').version;
  const read = name => fs.readFileSync(path.join('dist', name));
  const config = load(read('win-unpacked/resources/app-update.yml').toString());
  assert.equal(config.provider, 'github');
  assert.equal(config.owner + '/' + config.repo, process.env.UPDATE_REPO);
  verifyUpdate(version, load(read('latest.yml').toString()), read('Hearth-Setup-' + version + '.exe'));
}

module.exports = { verifyUpdate };
