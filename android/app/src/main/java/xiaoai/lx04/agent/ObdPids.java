package xiaoai.lx04.agent;

import android.util.Log;

import java.io.IOException;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/** Read-only OBD-II PIDs polled from the adapter. */
final class ObdPids {
    static final class Pid {
        final String id; // lowercase hex without leading 0x, e.g. "0c"
        final String name;
        final String unit;
        final int bytes;

        Pid(String id, String name, String unit, int bytes) {
            this.id = id;
            this.name = name;
            this.unit = unit;
            this.bytes = bytes;
        }
    }

    static final List<Pid> ALL = Collections.unmodifiableList(Arrays.asList(
            new Pid("04", "Engine Load", "%", 1),
            new Pid("05", "Engine Coolant Temperature", "°C", 1),
            new Pid("0b", "Intake Manifold Pressure", "kPa", 1),
            new Pid("0c", "Engine RPM", "RPM", 2),
            new Pid("0d", "Speed (OBD)", "km/h", 1),
            new Pid("0e", "Ignition Timing Advance", "°", 1),
            new Pid("0f", "Intake Air Temperature", "°C", 1),
            new Pid("10", "Mass Air Flow Rate", "g/s", 2),
            new Pid("11", "Throttle Position(Manifold)", "%", 1),
            new Pid("1f", "Run time since engine start", "s", 2),
            new Pid("2f", "Fuel Level (From Engine ECU)", "%", 1),
            new Pid("33", "Barometric Pressure", "kPa", 1),
            new Pid("42", "Voltage (Control Module)", "V", 2),
            new Pid("43", "Absolute Engine Load", "%", 2),
            new Pid("46", "Ambient air temp", "°C", 1),
            new Pid("5b", "Hybrid/EV Battery SOC", "%", 1),
            new Pid("5c", "Engine Oil Temperature", "°C", 1),
            new Pid("5e", "Engine Fuel Rate", "L/h", 2),
            new Pid("61", "Driver Demand Torque", "%", 1),
            new Pid("62", "Actual Engine Torque", "%", 1),
            new Pid("63", "Engine Reference Torque", "Nm", 2)
    ));

    private ObdPids() {}

    /** Filters ALL down to the PIDs the ECU reports as supported (Mode 01 0100/0120/0140/0160). */
    static List<Pid> detectSupported(Elm327Client client) {
        final String tag = "LX04Obd";
        Map<Integer, byte[]> bitmaps = new LinkedHashMap<>();
        int responses = 0;
        for (int base : new int[]{0x00, 0x20, 0x40, 0x60}) {
            String baseHex = String.format(java.util.Locale.US, "%02x", base);
            byte[] bitmap = null;
            try {
                bitmap = client.query(baseHex);
            } catch (IOException error) {
                Log.w(tag, "support bitmap " + baseHex + " failed: " + error.getMessage());
            }
            if (bitmap != null && bitmap.length >= 4) {
                bitmaps.put(base, bitmap);
                responses++;
            } else {
                bitmaps.put(base, new byte[4]);
            }
        }
        if (responses == 0) return ALL;
        List<Pid> supported = new ArrayList<>();
        StringBuilder names = new StringBuilder();
        for (Pid pid : ALL) {
            int id = Integer.parseInt(pid.id, 16);
            int base = ((id - 1) / 0x20) * 0x20;
            byte[] bitmap = bitmaps.get(base);
            int bit = id - base - 1;
            boolean ok = bitmap != null && bit >= 0 && bit < 32
                    && ((bitmap[bit / 8] >> (7 - (bit % 8))) & 1) != 0;
            if (ok) {
                supported.add(pid);
                if (names.length() > 0) names.append(',');
                names.append(pid.id);
            }
        }
        Log.i(tag, "supported PIDs: " + (names.length() == 0 ? "none" : names));
        return supported.isEmpty() ? ALL : supported;
    }

    static Double decode(String id, byte[] data) {
        if (data == null || data.length == 0) return null;
        int a = data[0] & 0xFF;
        int b = data.length > 1 ? data[1] & 0xFF : 0;
        switch (id) {
            case "04": // engine load %
                return a * 100.0 / 255.0;
            case "05": // coolant °C
                return (double) (a - 40);
            case "0b": // intake manifold pressure kPa
                return (double) a;
            case "0c": // RPM
                if (data.length < 2) return null;
                return ((a * 256) + b) / 4.0;
            case "0d": // speed km/h
                return (double) a;
            case "0e": // timing advance degrees
                return (a - 128) / 2.0;
            case "0f": // intake air temp °C
                return (double) (a - 40);
            case "10": // MAF g/s
                if (data.length < 2) return null;
                return ((a * 256) + b) / 100.0;
            case "11": // throttle %
                return a * 100.0 / 255.0;
            case "1f": // runtime s
                if (data.length < 2) return null;
                return (double) ((a * 256) + b);
            case "2f": // fuel level %
                return a * 100.0 / 255.0;
            case "33": // barometric pressure kPa
                return (double) a;
            case "42": // control module voltage V
                if (data.length < 2) return null;
                return ((a * 256) + b) / 1000.0;
            case "43": // absolute load %
                if (data.length < 2) return null;
                return ((a * 256) + b) * 100.0 / 255.0;
            case "46": // ambient air temp °C
                return (double) (a - 40);
            case "5b": // hybrid/EV battery remaining charge %
                return a * 100.0 / 255.0;
            case "5c": // engine oil temperature °C
                return (double) (a - 40);
            case "5e": // engine fuel rate L/h
                if (data.length < 2) return null;
                return ((a * 256) + b) / 20.0;
            case "61": // driver demand engine torque %
                return (double) (a - 125);
            case "62": // actual engine torque %
                return (double) (a - 125);
            case "63": // engine reference torque Nm
                if (data.length < 2) return null;
                return (double) ((a * 256) + b);
            default:
                return null;
        }
    }
}
