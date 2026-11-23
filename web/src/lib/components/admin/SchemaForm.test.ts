// @vitest-environment happy-dom
import { beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import SchemaForm from './SchemaForm.svelte';

const schema = {
  type: 'object',
  required: ['url', 'token'],
  properties: {
    url: { type: 'string', format: 'uri', title: 'Adresse' },
    token: { type: 'string', format: 'password', title: 'Token' },
    mode: { type: 'string', enum: ['read_only', 'control'], title: 'Modus' },
    retries: { type: 'integer', minimum: 1, maximum: 5, title: 'Versuche' },
    verbose: { type: 'boolean', title: 'Ausführlich' }
  }
};

beforeEach(() => locale.set('de'));

test('SchemaForm renders password field masked and keeps "********" untouched', async () => {
  const onsubmit = vi.fn();
  render(SchemaForm, { schema, value: { url: 'http://ha.local:8123', token: '********' }, onsubmit });
  const token = screen.getByLabelText('Token') as HTMLInputElement;
  expect(token.type).toBe('password');
  expect(token.value).toBe('********');
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(onsubmit).toHaveBeenCalledTimes(1);
  expect(onsubmit.mock.calls[0][0]).toMatchObject({ url: 'http://ha.local:8123', token: '********' });
});

test('SchemaForm validates required uri', async () => {
  const onsubmit = vi.fn();
  render(SchemaForm, { schema, value: { token: 'x' }, onsubmit });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(onsubmit).not.toHaveBeenCalled();
  expect(screen.getByText('Pflichtfeld.')).toBeTruthy();
  await fireEvent.input(screen.getByLabelText(/Adresse/), { target: { value: 'kein uri' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(onsubmit).not.toHaveBeenCalled();
  expect(screen.getByText('Keine gültige Adresse (URI).')).toBeTruthy();
  await fireEvent.input(screen.getByLabelText(/Adresse/), { target: { value: 'https://ha.example/' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(onsubmit).toHaveBeenCalledTimes(1);
});

test('SchemaForm checks number bounds and builds typed values', async () => {
  const onsubmit = vi.fn();
  render(SchemaForm, { schema, value: { url: 'http://a.b', token: 't' }, onsubmit });
  await fireEvent.input(screen.getByLabelText('Versuche'), { target: { value: '9' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(onsubmit).not.toHaveBeenCalled();
  expect(screen.getByText('Höchstens 5.')).toBeTruthy();
  await fireEvent.input(screen.getByLabelText('Versuche'), { target: { value: '3' } });
  await fireEvent.change(screen.getByLabelText('Modus'), { target: { value: 'control' } });
  await fireEvent.click(screen.getByLabelText('Ausführlich'));
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(onsubmit.mock.calls[0][0]).toEqual({ url: 'http://a.b', token: 't', mode: 'control', retries: 3, verbose: true });
});

test('unsupported constructs fall back to a read-only JSON view and keep their value', async () => {
  const onsubmit = vi.fn();
  const s = {
    type: 'object',
    properties: { name: { type: 'string', title: 'Name' }, list: { type: 'array', items: { type: 'object' }, title: 'Liste' } }
  };
  render(SchemaForm, { schema: s, value: { name: 'n', list: [{ a: 1 }, { b: 2 }] }, onsubmit });
  const area = screen.getByLabelText('Liste') as HTMLTextAreaElement;
  expect(area.readOnly).toBe(true);
  expect(JSON.parse(area.value)).toEqual([{ a: 1 }, { b: 2 }]);
  expect(screen.getByText(/nicht bearbeitet werden/)).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(onsubmit.mock.calls[0][0]).toEqual({ name: 'n', list: [{ a: 1 }, { b: 2 }] });
});

test('a schema that is not an object with properties falls back completely', () => {
  render(SchemaForm, { schema: { type: 'array' }, value: [1], onsubmit: () => {} });
  expect(screen.getByText(/nicht bearbeitet werden/)).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Speichern' })).toBeNull();
});

test('schema strings are shown as text, never as HTML', () => {
  const s = { type: 'object', properties: { a: { type: 'string', title: '<img src=x onerror=alert(1)>' } } };
  const { container } = render(SchemaForm, { schema: s, value: {}, onsubmit: () => {} });
  expect(container.querySelector('img')).toBeNull();
  expect(container.textContent).toContain('<img src=x');
});

test('array of strings is edited one per line and sent back as a list', async () => {
  const onsubmit = vi.fn();
  const s = {
    type: 'object',
    properties: { domains: { type: 'array', items: { type: 'string' }, uniqueItems: true, maxItems: 3, title: 'Domänen' } }
  };
  render(SchemaForm, { schema: s, value: { domains: ['a', 'b'] }, onsubmit });
  const area = screen.getByLabelText('Domänen') as HTMLTextAreaElement;
  expect(area.readOnly).toBe(false);
  expect(area.value).toBe('a\nb');
  await fireEvent.input(area, { target: { value: ' a \n\nb\na' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(onsubmit).not.toHaveBeenCalled();
  expect(screen.getByText('Jeder Eintrag darf nur einmal vorkommen.')).toBeTruthy();
  await fireEvent.input(area, { target: { value: ' x \n\n y ' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(onsubmit.mock.calls[0][0]).toEqual({ domains: ['x', 'y'] });
  await fireEvent.input(area, { target: { value: '1\n2\n3\n4' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(screen.getByText('Höchstens 3 Einträge.')).toBeTruthy();
});

test('number arrays are validated and typed', async () => {
  const onsubmit = vi.fn();
  const s = { type: 'object', properties: { ports: { type: 'array', items: { type: 'integer' }, title: 'Ports' } } };
  render(SchemaForm, { schema: s, value: {}, onsubmit });
  await fireEvent.input(screen.getByLabelText('Ports'), { target: { value: '80\nx' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(onsubmit).not.toHaveBeenCalled();
  await fireEvent.input(screen.getByLabelText('Ports'), { target: { value: '80\n443' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(onsubmit.mock.calls[0][0]).toEqual({ ports: [80, 443] });
});

test('plugin translations label fields and enum options; unknown keys fall back to the property name', () => {
  const s = {
    type: 'object',
    properties: {
      mode: { type: 'string', enum: ['read_only', 'control'], title: 'hass.config.mode' },
      other: { type: 'string', title: 'hass.config.unknown' }
    }
  };
  const translations = {
    de: { 'hass.config.mode': 'Modus', 'hass.config.mode.read_only': 'Nur lesen', 'hass.config.mode.control': 'Lesen und steuern' },
    en: { 'hass.config.mode': 'Mode' }
  };
  render(SchemaForm, { schema: s, value: {}, onsubmit: () => {}, translations });
  expect(screen.getByLabelText('Modus')).toBeTruthy();
  expect(screen.getByRole('option', { name: 'Nur lesen' })).toBeTruthy();
  expect(screen.getByRole('option', { name: 'Lesen und steuern' })).toBeTruthy();
  expect(screen.getByLabelText('other')).toBeTruthy();
});

test('the first keystroke into a masked secret clears the mask', async () => {
  const onsubmit = vi.fn();
  render(SchemaForm, { schema, value: { url: 'http://a.b', token: '********' }, onsubmit });
  const token = screen.getByLabelText('Token') as HTMLInputElement;
  await fireEvent(token, new InputEvent('beforeinput', { bubbles: true, cancelable: true, data: 'n', inputType: 'insertText' }));
  expect(token.value).toBe('');
  await fireEvent.input(token, { target: { value: 'neu' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(onsubmit.mock.calls[0][0]).toMatchObject({ token: 'neu' });
});

test('SchemaForm offers dynamic choice sets for a format (select and ticks)', async () => {
  const onsubmit = vi.fn();
  const s = {
    type: 'object',
    required: ['list_id'],
    properties: {
      list_id: { type: 'string', format: 'task-list', title: 'Liste' },
      list_ids: { type: 'array', items: { type: 'string', format: 'task-list' }, title: 'Listen' }
    }
  };
  const choices = { 'task-list': [{ value: 'l1', label: 'Bad' }, { value: 'l2', label: 'Küche' }] };
  render(SchemaForm, { schema: s, value: { list_id: 'l2', list_ids: ['hidden'] }, choices, onsubmit });
  const select = screen.getByLabelText(/Liste/) as HTMLSelectElement;
  expect([...select.options].map((o) => o.textContent)).toEqual(['Bad', 'Küche']);
  expect(select.value).toBe('l2');
  await fireEvent.click(screen.getByRole('checkbox', { name: 'Küche' }));
  await fireEvent.click(screen.getByRole('checkbox', { name: 'Bad' }));
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  // In the order of the choices; a value not among them stays.
  expect(onsubmit.mock.calls[0][0]).toEqual({ list_id: 'l2', list_ids: ['l1', 'l2', 'hidden'] });
});

test('usesFormat finds a format on properties and array items only', async () => {
  const { usesFormat } = await import('$lib/admin/schema');
  expect(usesFormat({ type: 'object', properties: { a: { type: 'string', format: 'task-list' } } }, 'task-list')).toBe(true);
  expect(usesFormat({ type: 'object', properties: { a: { type: 'array', items: { type: 'string', format: 'task-list' } } } }, 'task-list')).toBe(true);
  expect(usesFormat({ type: 'object', properties: { a: { type: 'string', description: '"format":"task-list"' } } }, 'task-list')).toBe(false);
  expect(usesFormat({}, 'task-list')).toBe(false);
});
