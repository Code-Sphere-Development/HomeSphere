// @vitest-environment happy-dom
import { beforeEach, describe, expect, test } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Harness from './Harness.svelte';

const json = () => JSON.parse(screen.getByTestId('json').textContent!);

beforeEach(() => locale.set('de'));

describe('message placeholder help', () => {
  test('lists the placeholders and inserts one into the text', async () => {
    render(Harness, { kind: 'action', initial: { type: 'notify', level: 'info', title: '', body: 'Fenster', recipients: { admins: true } } });
    const help = screen.getByTestId('placeholders');
    expect(help.textContent).toContain('{trigger_id}');
    expect(help.textContent).toContain('{state:<Fähigkeit>}');
    await fireEvent.click(screen.getByLabelText('{value} einfügen'));
    await fireEvent.click(screen.getByLabelText('{area} einfügen'));
    expect(json().body).toBe('Fenster {value} {area}');
  });
});
