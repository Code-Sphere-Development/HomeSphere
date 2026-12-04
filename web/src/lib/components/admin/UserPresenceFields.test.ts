// @vitest-environment happy-dom
import { expect, test } from 'vitest';
import { render } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import UserPresenceFields from './UserPresenceFields.svelte';

test('a configured source stays selectable even when its device is not in the list', () => {
  locale.set('de');
  const form = { sources: ['cap-gone'], auto: [], minutes: 3 };
  const { container } = render(UserPresenceFields, { form, devices: [] });
  const opts = [...container.querySelectorAll('select[multiple] option')] as HTMLOptionElement[];
  expect(opts.map((o) => o.value)).toEqual(['cap-gone']);
  expect(opts[0].selected).toBe(true);
});
