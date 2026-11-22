# Synthetic Home Assistant automation fixtures

These files are **synthetic**. They were written by hand in the format Home Assistant
returns for `config/automation/config` (the automation configuration JSON, as stored in
`automations.yaml`), modelled on the documented schema at
https://www.home-assistant.io/docs/automation/ . They were **not** recorded from a real
installation: no real Home Assistant was contacted to create them, and the entity names are
made up.

The file name is the automation id (the `id` field of the configuration).
`../states_automations.json` holds the matching `automation.*` entries of `get_states`
(`attributes.id` is the automation id, `state` is `on` or `off`).

| id | pattern | expected result |
| --- | --- | --- |
| 1700000000001 | presence switch: nobody home (for 3 min) turns the lights off | translatable |
| 1700000000002 | motion light with wait_for_trigger and delay | translatable (notes) |
| 1700000000003 | button double press (device trigger), `repeat` action | partial |
| 1700000000004 | sun based cover, weekdays | translatable |
| 1700000000005 | notify on water leak, `wait_template`, red light | partial (the rest after the wait is cut) |
| 1700000000006 | no actions, only toggled by others | untranslatable, suggest a mode |
| 1700000000007 | legacy keys (`platform`, `service`), HA start, lock; template inside an `or` | untranslatable (the template would loosen the condition) |
