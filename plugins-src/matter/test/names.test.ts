import { describe, expect, test } from "vitest";
import { DeviceType, humanizeId, mapNode, type NodeSnapshot } from "../src/mapping.js";

const sensorNode: NodeSnapshot = {
  nodeId: "5",
  basic: { nodeLabel: "Flur Sensor", productName: "Sensor X" },
  endpoints: [
    { number: 1, deviceTypes: [DeviceType.TemperatureSensor], clusters: { temperatureMeasurement: { measuredValue: 2150 } } },
    { number: 2, deviceTypes: [DeviceType.TemperatureSensor], clusters: { temperatureMeasurement: { measuredValue: 1900 } } },
    { number: 3, deviceTypes: [0x0307], clusters: { relativeHumidityMeasurement: { measuredValue: 4000 } } },
    { number: 4, deviceTypes: [DeviceType.OnOffLight], clusters: { onOff: { onOff: true } } },
    { number: 5, deviceTypes: [], clusters: { powerSource: { featureMap: { battery: true } }, ikeaAirPurifier: {} } },
  ],
} as never;

const names = (n: NodeSnapshot, loc?: "de" | "en") => mapNode(n, undefined, loc).device.capabilities.map((c) => [c.key, c.name]);

describe("capability names", () => {
  test("German is the default and the system language", () => {
    expect(names(sensorNode)).toEqual(names(sensorNode, "de"));
    expect(Object.fromEntries(names(sensorNode, "de"))).toMatchObject({
      "1_temperature": "Temperatur 1",
      "2_temperature": "Temperatur 2",
      "3_humidity": "Luftfeuchtigkeit",
      "4_light": "Licht",
      "5_battery": "Batterie",
      "5_raw_ikeaAirPurifier": "Rohdaten: Ikea air purifier",
    });
  });

  test("English names, numbered variants included", () => {
    expect(Object.fromEntries(names(sensorNode, "en"))).toMatchObject({
      "1_temperature": "Temperature 1",
      "2_temperature": "Temperature 2",
      "3_humidity": "Humidity",
      "4_light": "Light",
      "5_battery": "Battery",
      "5_raw_ikeaAirPurifier": "Raw: Ikea air purifier",
    });
  });

  test("the device name is the node label and is not translated", () => {
    expect(mapNode(sensorNode, undefined, "de").device.name).toBe("Flur Sensor");
    expect(mapNode(sensorNode, undefined, "en").device.name).toBe("Flur Sensor");
  });

  test("diagnostics and the hub fallback are translated", () => {
    const hub = { nodeId: "1", basic: { productName: "Hub" }, endpoints: [{ number: 1, deviceTypes: [DeviceType.Aggregator], clusters: {} }] } as never;
    expect(names(hub, "de").map((x) => x[1])).toContain("Bridge");
    const bare = { nodeId: "2", basic: {}, endpoints: [{ number: 0, deviceTypes: [], clusters: {} }] } as never;
    expect(names(bare, "de").map((x) => x[1])).toEqual(["Allgemein"]);
    expect(names(bare, "en").map((x) => x[1])).toEqual(["Generic"]);
  });

  test("wheel directions follow the language", () => {
    const sw = { featureMap: { momentarySwitch: true } };
    const tags = (...rest: Record<string, unknown>[]) => ({ tagList: [{ mfgCode: null, namespaceId: 8, tag: 6, label: "1" }, ...rest] });
    const n = { nodeId: "12", basic: {}, endpoints: [
      { number: 1, deviceTypes: [15], clusters: { switch: sw, descriptor: tags({ namespaceId: 67, tag: 3 }, { namespaceId: 67, tag: 8, label: "rotary" }) } },
      { number: 2, deviceTypes: [15], clusters: { switch: sw, descriptor: tags({ namespaceId: 67, tag: 2 }, { namespaceId: 67, tag: 8, label: "button" }) } },
    ] } as never;
    expect(names(n, "de").filter((x) => x[0] !== "0_rssi").map((x) => x[1])).toEqual(["Rad 1 im Uhrzeigersinn", "Taste 1"]);
    expect(names(n, "en").filter((x) => x[0] !== "0_rssi").map((x) => x[1])).toEqual(["Wheel 1 clockwise", "Button 1"]);
  });

  test("humanizeId reads camelCase ids", () => {
    expect(humanizeId("emptyOne")).toBe("Empty one");
    expect(humanizeId("x")).toBe("X");
  });

  test("enum values get labels in the system language, the values stay raw", () => {
    const n = { nodeId: "6", basic: {}, endpoints: [
      { number: 1, deviceTypes: [], clusters: { thermostat: { featureMap: { heating: true, cooling: true } }, airQuality: {} } },
    ] } as never;
    const caps = (loc: "de" | "en") => Object.fromEntries(mapNode(n, undefined, loc).device.capabilities.map((c) => [c.key, c.attributes]));
    const de = caps("de");
    expect(de["1_climate"]).toMatchObject({ modes: ["off", "heat", "cool", "auto"], mode_labels: { off: "Aus", heat: "Heizen", cool: "Kühlen", auto: "Automatisch" } });
    expect(de["1_air_quality"]).toMatchObject({ options: expect.arrayContaining(["very_poor"]), value_labels: { good: "Gut", very_poor: "Sehr schlecht" } });
    expect(caps("en")["1_climate"]).toMatchObject({ mode_labels: { off: "Off", heat: "Heat" } });
  });
});
