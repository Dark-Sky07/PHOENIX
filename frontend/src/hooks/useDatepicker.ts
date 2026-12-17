import { useDefaultSettings } from '@/api/queries/useDefaultSettings';

type Calendar = 'gregorian' | 'jalalian';

// The selected calendar is part of the shared default-settings snapshot. This
// keeps every date control in sync without each mounted control issuing its own
// request for the same small payload.
export function useDatepicker() {
  const defaults = useDefaultSettings();
  const datepicker: Calendar = defaults.data?.datepicker === 'jalalian' ? 'jalalian' : 'gregorian';
  return { datepicker };
}
