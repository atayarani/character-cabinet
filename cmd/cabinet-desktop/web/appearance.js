// Desktop Kit v0.5.0 (a6e2ba6) · web/appearance/ghostty.mjs
import { mountAppearance } from './ghostty.mjs';

const preferenceKey = 'ccm-appearance';
const roles = ['background', 'foreground', 'accent', 'accent-text', 'selection-bg', 'selection-fg', 'danger', 'success', 'warning'];
const defaults = {
  dark: { danger: '#f87171', success: '#4ade80', warning: '#fbbf24' },
  light: { danger: '#b91c1c', success: '#166534', warning: '#92400e' },
};

export function setupAppearance(window) {
  const { document } = window;
  const get = id => document.getElementById(id);
  get('appearance').addEventListener('click', () => get('appearance-dialog').showModal());
  return mountAppearance({
    doc: document,
    select: get('appearance-mode'),
    fileInput: get('appearance-file'),
    importButton: get('appearance-import'),
    removeButton: get('appearance-remove'),
    status: get('appearance-status'),
    roles,
    defaults,
    storage: {
      get: () => JSON.parse(window.localStorage.getItem(preferenceKey)),
      set: state => window.localStorage.setItem(preferenceKey, JSON.stringify(state)),
    },
  });
}

if (typeof window !== 'undefined') setupAppearance(window);
