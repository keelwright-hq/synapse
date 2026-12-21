const api = {
  get(path) { return fetch(path); },
};

export function lookupUser(name) {
  return api.get(`api/v1/users/by-name/${name}`);
}

export function createUser(body) {
  return fetch('api/v1/users', { method: 'POST', body: JSON.stringify(body) });
}

export function inviteUser(body) {
  return fetch('api/v1/users/invite', { method: 'POST', body: JSON.stringify(body) });
}

export function loadTemplate() {
  return fetch('templates/user-row.html');
}

export function loadOne() {
  return fetch('users');
}
