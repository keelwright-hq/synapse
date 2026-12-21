import { api } from './api.js';

export function lookupUser(name) {
  return api.get(`api/v1/admin/users/${name}`);
}

export function createUser(body) {
  return fetch('api/v1/admin/users', { method: 'POST', body: JSON.stringify(body) });
}

export function loadRowTemplate() {
  return fetch('templates/user-row.html');
}
