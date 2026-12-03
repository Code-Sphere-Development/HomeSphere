import {
  mdiWeatherCloudy,
  mdiWeatherCloudyAlert,
  mdiWeatherFog,
  mdiWeatherHail,
  mdiWeatherLightningRainy,
  mdiWeatherNight,
  mdiWeatherNightPartlyCloudy,
  mdiWeatherPartlyCloudy,
  mdiWeatherPartlyRainy,
  mdiWeatherPartlySnowy,
  mdiWeatherPouring,
  mdiWeatherRainy,
  mdiWeatherSnowy,
  mdiWeatherSnowyRainy,
  mdiWeatherSunny,
  mdiWeatherWindy
} from '@mdi/js';
import type { WeatherCondition } from './home-data';

/** mdi weather-* symbol of a condition; clear and partly cloudy have a night variant. */
export function weatherIcon(condition: WeatherCondition, isDay = true): string {
  switch (condition) {
    case 'clear':
      return isDay ? mdiWeatherSunny : mdiWeatherNight;
    case 'partly_cloudy':
      return isDay ? mdiWeatherPartlyCloudy : mdiWeatherNightPartlyCloudy;
    case 'cloudy':
      return mdiWeatherCloudy;
    case 'fog':
      return mdiWeatherFog;
    case 'drizzle':
    case 'showers':
      return mdiWeatherPartlyRainy;
    case 'rain':
      return mdiWeatherRainy;
    case 'heavy_rain':
      return mdiWeatherPouring;
    case 'freezing_rain':
    case 'sleet':
      return mdiWeatherSnowyRainy;
    case 'snow':
      return mdiWeatherSnowy;
    case 'snow_showers':
      return mdiWeatherPartlySnowy;
    case 'thunderstorm':
      return mdiWeatherLightningRainy;
    case 'hail':
      return mdiWeatherHail;
    case 'windy':
      return mdiWeatherWindy;
    default:
      return mdiWeatherCloudyAlert;
  }
}
