package xiaoai.lx04.agent;

import android.Manifest;
import android.bluetooth.BluetoothAdapter;
import android.bluetooth.BluetoothDevice;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.pm.PackageManager;
import android.os.Handler;
import android.os.Looper;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.Collections;
import java.util.Comparator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

/** Bluetooth discovery and pairing for the OBD device, driven from the web config page. */
final class ObdScanner {
    private static final long SCAN_MILLIS = 12_000L;

    private static final class DeviceInfo {
        String address;
        String name;
        boolean bonded;
        String type;
        int rssi;
    }

    private static Context appContext;
    private static boolean receiverRegistered;
    private static final Map<String, DeviceInfo> devices = new LinkedHashMap<>();
    private static volatile boolean scanning;
    private static volatile String bondMac = "";
    private static volatile String bondState = "";
    private static volatile String pairMessage = "";
    private static final Handler mainHandler = new Handler(Looper.getMainLooper());

    private static final Runnable STOP_SCAN = new Runnable() {
        @Override
        public void run() {
            stopScan();
        }
    };

    private static final BroadcastReceiver RECEIVER = new BroadcastReceiver() {
        @Override
        public void onReceive(Context context, Intent intent) {
            String action = intent.getAction();
            if (BluetoothAdapter.ACTION_DISCOVERY_FINISHED.equals(action)) {
                scanning = false;
                return;
            }
            if (BluetoothDevice.ACTION_FOUND.equals(action)) {
                BluetoothDevice device = intent.getParcelableExtra(BluetoothDevice.EXTRA_DEVICE);
                if (device == null || device.getAddress() == null) return;
                int rssi = intent.getShortExtra(BluetoothDevice.EXTRA_RSSI, (short) 0);
                synchronized (devices) {
                    DeviceInfo info = devices.get(device.getAddress());
                    if (info == null) {
                        info = new DeviceInfo();
                        info.address = device.getAddress();
                        devices.put(info.address, info);
                    }
                    String name = null;
                    try {
                        name = device.getName();
                    } catch (SecurityException ignored) {
                    }
                    if (name != null && !name.trim().isEmpty()) info.name = name.trim();
                    info.bonded = device.getBondState() == BluetoothDevice.BOND_BONDED;
                    info.type = deviceType(device.getType());
                    info.rssi = rssi;
                }
                return;
            }
            if (BluetoothDevice.ACTION_BOND_STATE_CHANGED.equals(action)) {
                BluetoothDevice device = intent.getParcelableExtra(BluetoothDevice.EXTRA_DEVICE);
                int state = intent.getIntExtra(BluetoothDevice.EXTRA_BOND_STATE, BluetoothDevice.BOND_NONE);
                if (device == null) return;
                String address = device.getAddress();
                synchronized (devices) {
                    DeviceInfo info = devices.get(address);
                    if (info != null) {
                        if (device.getBondState() == BluetoothDevice.BOND_BONDED) info.bonded = true;
                    }
                }
                if (address.equalsIgnoreCase(bondMac)) {
                    if (state == BluetoothDevice.BOND_BONDING) {
                        bondState = "pairing";
                        pairMessage = "配对中，请在车机屏幕确认";
                    } else if (state == BluetoothDevice.BOND_BONDED) {
                        bondState = "bonded";
                        pairMessage = "配对成功";
                    } else {
                        bondState = "failed";
                        pairMessage = "配对未完成（可能已取消或需要 PIN）";
                    }
                }
            }
        }
    };

    private ObdScanner() {}

    static synchronized void init(Context context) {
        appContext = context.getApplicationContext();
        if (receiverRegistered) return;
        IntentFilter filter = new IntentFilter();
        filter.addAction(BluetoothDevice.ACTION_FOUND);
        filter.addAction(BluetoothAdapter.ACTION_DISCOVERY_FINISHED);
        filter.addAction(BluetoothDevice.ACTION_BOND_STATE_CHANGED);
        appContext.registerReceiver(RECEIVER, filter);
        receiverRegistered = true;
    }

    static boolean hasLocationPermission(Context context) {
        return context.checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION) == PackageManager.PERMISSION_GRANTED
                || context.checkSelfPermission(Manifest.permission.ACCESS_COARSE_LOCATION) == PackageManager.PERMISSION_GRANTED;
    }

    static void startScan() {
        if (appContext == null) throw new IllegalStateException("蓝牙模块未初始化");
        BluetoothAdapter adapter = BluetoothAdapter.getDefaultAdapter();
        if (adapter == null) throw new IllegalStateException("没有蓝牙适配器");
        if (!adapter.isEnabled()) throw new IllegalStateException("蓝牙未开启");
        if (!hasLocationPermission(appContext)) throw new IllegalStateException("需要定位权限才能扫描蓝牙设备");
        synchronized (devices) {
            devices.clear();
        }
        mainHandler.removeCallbacks(STOP_SCAN);
        if (adapter.isDiscovering()) adapter.cancelDiscovery();
        scanning = true;
        if (!adapter.startDiscovery()) {
            scanning = false;
            throw new IllegalStateException("启动蓝牙扫描失败");
        }
        mainHandler.postDelayed(STOP_SCAN, SCAN_MILLIS);
    }

    static void stopScan() {
        mainHandler.removeCallbacks(STOP_SCAN);
        BluetoothAdapter adapter = BluetoothAdapter.getDefaultAdapter();
        if (adapter != null && adapter.isDiscovering()) {
            try {
                adapter.cancelDiscovery();
            } catch (SecurityException ignored) {
            }
        }
        scanning = false;
    }

    static JSONObject pair(String mac, String name) throws JSONException {
        init(appContext);
        BluetoothAdapter adapter = BluetoothAdapter.getDefaultAdapter();
        if (adapter == null) throw new IllegalStateException("没有蓝牙适配器");
        if (!adapter.isEnabled()) throw new IllegalStateException("蓝牙未开启");
        BluetoothDevice device;
        try {
            device = adapter.getRemoteDevice(mac);
        } catch (IllegalArgumentException error) {
            throw new IllegalArgumentException("蓝牙 MAC 地址无效");
        }
        if (device.getBondState() == BluetoothDevice.BOND_BONDED) {
            bondMac = mac;
            bondState = "bonded";
            pairMessage = "设备已配对";
            return statusJson();
        }
        stopScan();
        boolean started;
        try {
            started = device.createBond();
        } catch (SecurityException error) {
            throw new IllegalStateException("没有配对权限");
        }
        if (!started) throw new IllegalStateException("无法发起配对");
        bondMac = mac;
        bondState = "pairing";
        pairMessage = "已发起配对，请在车机屏幕确认";
        synchronized (devices) {
            DeviceInfo info = devices.get(mac);
            if (info == null) {
                info = new DeviceInfo();
                info.address = mac;
                info.name = name == null ? "" : name.trim();
                info.type = deviceType(device.getType());
                devices.put(mac, info);
            } else if (name != null && !name.trim().isEmpty()) {
                info.name = name.trim();
            }
        }
        return statusJson();
    }

    static JSONObject statusJson() throws JSONException {
        BluetoothAdapter adapter = BluetoothAdapter.getDefaultAdapter();
        JSONObject out = new JSONObject();
        out.put("permission_granted", appContext != null && hasLocationPermission(appContext));
        out.put("bluetooth_enabled", adapter != null && adapter.isEnabled());
        out.put("scanning", scanning);
        out.put("bond_mac", bondMac);
        out.put("bond_state", bondState);
        out.put("pair_message", pairMessage);
        JSONArray list = new JSONArray();
        List<DeviceInfo> copy;
        synchronized (devices) {
            copy = new ArrayList<>(devices.values());
        }
        Collections.sort(copy, new Comparator<DeviceInfo>() {
            @Override
            public int compare(DeviceInfo left, DeviceInfo right) {
                if (left.bonded != right.bonded) return left.bonded ? -1 : 1;
                return right.rssi - left.rssi;
            }
        });
        for (DeviceInfo info : copy) {
            JSONObject item = new JSONObject();
            item.put("mac", info.address);
            item.put("name", info.name == null || info.name.isEmpty() ? "(未知设备)" : info.name);
            item.put("bonded", info.bonded);
            item.put("type", info.type);
            item.put("rssi", info.rssi);
            list.put(item);
        }
        out.put("devices", list);
        return out;
    }

    private static String deviceType(int type) {
        switch (type) {
            case BluetoothDevice.DEVICE_TYPE_CLASSIC:
                return "Classic";
            case BluetoothDevice.DEVICE_TYPE_LE:
                return "BLE";
            case BluetoothDevice.DEVICE_TYPE_DUAL:
                return "Dual";
            default:
                return "Unknown";
        }
    }
}
