package xiaoai.lx04.agent;

import java.util.Arrays;
import java.util.Collections;
import java.util.List;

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
            new Pid("0f", "Intake Air Temperature", "°C", 1),
            new Pid("10", "Mass Air Flow Rate", "g/s", 2),
            new Pid("11", "Throttle Position(Manifold)", "%", 1),
            new Pid("1f", "Run time since engine start", "s", 2),
            new Pid("2f", "Fuel Level (From Engine ECU)", "%", 1),
            new Pid("42", "Voltage (Control Module)", "V", 2),
            new Pid("46", "Ambient air temp", "°C", 1)
    ));

    private ObdPids() {}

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
            case "42": // control module voltage V
                if (data.length < 2) return null;
                return ((a * 256) + b) / 1000.0;
            case "46": // ambient air temp °C
                return (double) (a - 40);
            default:
                return null;
        }
    }
}
