export interface Column<R> {
  key: string;
  label: string;
  sortable?: boolean;
  /** The value shown, sorted and searched (default: row[key]). */
  value?: (row: R) => string | number | boolean | null | undefined;
  /** Sort key when it differs from what is shown (e.g. several fields in order). */
  sortValue?: (row: R) => string | number | boolean | null | undefined;
}

export interface Sort {
  key: string;
  dir: 'asc' | 'desc';
}
