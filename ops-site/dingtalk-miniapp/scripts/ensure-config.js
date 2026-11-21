const fs = require('fs');
const path = require('path');

const root = path.resolve(__dirname, '..');
const target = path.join(root, 'ding.config.json');
const example = path.join(root, 'ding.config.example.json');

if (!fs.existsSync(target)) {
  fs.copyFileSync(example, target);
  console.log('Created local ding.config.json from ding.config.example.json');
}
