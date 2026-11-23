/** A reactive stand-in for $app/state's page in this route's test (the params change on a link). */
export const route = $state({ params: { source: 'official', type: 'widget', id: 'a' } });
