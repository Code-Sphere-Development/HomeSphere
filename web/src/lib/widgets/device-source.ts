import { createEnergySource } from './energy-source';

/**
 * The viewer's own device list for the widgets bound to no capability (Wetter,
 * Anwesenheit, Temperaturen, Fenster & Türen, Akkus): one shared load while
 * at least one widget subscribes, reloaded when access, devices or the
 * connection change. Nothing here goes beyond what the core lets the viewer see.
 */
export const deviceSource = createEnergySource();
