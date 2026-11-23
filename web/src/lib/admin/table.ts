type Scalar = string | number | boolean | null | undefined;

/** A scalar, or a tuple compared element by element. */
export type SortKey = Scalar | Scalar[];

export interface Column<R> {
  key: string;
  label: string;
  sortable?: boolean;
  /** The value shown, sorted and searched (default: row[key]). */
  value?: (row: R) => string | number | boolean | null | undefined;
  /** Sort key when it differs from what is shown (e.g. several fields in order). */
  sortValue?: (row: R) => SortKey;
}

export interface Sort {
  key: string;
  dir: 'asc' | 'desc';
}

/** An active filter of a FilterBar, shown as a removable chip. */
export interface FilterChip {
  key: string;
  label: string;
  remove: () => void;
}
