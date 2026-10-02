import { mount } from 'svelte';
import seg7 from 'dseg/fonts/DSEG7-Classic/DSEG7Classic-Bold.woff2?url';
import seg14 from 'dseg/fonts/DSEG14-Classic/DSEG14Classic-Bold.woff2?url';
import './app.css';
import App from './App.svelte';

// Seven/fourteen-segment LCD fonts (DSEG, SIL Open Font License 1.1).
for (const [family, url] of [['DSEG7', seg7], ['DSEG14', seg14]] as const) {
  const face = new FontFace(family, `url(${url})`);
  face.load().then((f) => document.fonts.add(f)).catch(() => {});
}

export default mount(App, { target: document.getElementById('app')! });
