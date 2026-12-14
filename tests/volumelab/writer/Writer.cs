// Independent filesystem workload. No driver handle, admission callback,
// raw volume I/O, network or access to the reader's expected trace.
using System;
using System.IO;
using System.IO.MemoryMappedFiles;
using System.Runtime.InteropServices;
using System.Text;
using System.Text.RegularExpressions;
using Microsoft.Win32;

internal static class Writer
{
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode)]
    private static extern bool GetVolumeNameForVolumeMountPoint(
        string root, StringBuilder name, int size);

    private static void Require(bool condition)
    {
        if (!condition) throw new InvalidOperationException("Wrong disposable fixture");
    }

    private static int Main(string[] args)
    {
        const string guest = "SIMM909-SRC";
        const string key = @"HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Virtual Machine\Guest\Parameters";
        string trial = Environment.GetEnvironmentVariable("SIMM_VOLUME_TRIAL");
        string guid = Environment.GetEnvironmentVariable("SIMM_SCRATCH_GUID");
        Require(Environment.MachineName == guest && Environment.GetEnvironmentVariable("SIMM_VOLUME_LAB") == guest);
        Require((string)Registry.GetValue(key, "VirtualMachineName", null) == guest);
        Require(String.Equals((string)Registry.GetValue(key, "PhysicalHostName", null), "DESKTOP",
            StringComparison.OrdinalIgnoreCase));
        Require(args.Length == 1 && (args[0] == "cached" || args[0] == "mapped" ||
            args[0] == "overwrite" || args[0] == "mixed"));
        Require(trial != null && Regex.IsMatch(trial, @"\A[0-9a-f]{32}\z"));
        var path = new StringBuilder(128);
        Require(GetVolumeNameForVolumeMountPoint(@"X:\", path, path.Capacity));
        Require(String.Equals(path.ToString(), @"\\?\Volume" + guid + @"\", StringComparison.OrdinalIgnoreCase));
        var drive = new DriveInfo("X");
        Require(drive.DriveFormat == "NTFS" && drive.VolumeLabel == "SIMM909DRV");
        string file = @"X:\SIMM909-" + trial + ".bin";
        Require((File.GetAttributes(file) & FileAttributes.ReparsePoint) == 0);
        using (var f = new FileStream(file, FileMode.Open, FileAccess.ReadWrite, FileShare.None, 4096))
        {
            var header = new byte[32];
            Require(f.Length == 131072 && f.Read(header, 0, 32) == 32 && Encoding.ASCII.GetString(header) == trial);
            var offsets = new int[] { 16384, 65536, 16384, 32768, 65536, 16384 };
            var modes = new string[] { "cached", "mapped", "overwrite" };
            bool mixed = args[0] == "mixed";
            for (int i = 0; i < (mixed ? 108 : offsets.Length); ++i)
            {
                // Each group of six changes exercises one write path. The
                // pacing is independent of capture and journal progress.
                if (mixed) System.Threading.Thread.Sleep(125);
                string mode = mixed ? modes[(i / offsets.Length) % modes.Length] : args[0];
                int offset = offsets[i % offsets.Length];
                var payload = new byte[4096];
                for (int j = 0; j < payload.Length; ++j)
                    payload[j] = (byte)((i + 1) * 43 + j * 11 + (j >> 5));
                if (mode == "mapped")
                {
                    using (var mm = MemoryMappedFile.CreateFromFile(f, null, f.Length,
                        MemoryMappedFileAccess.ReadWrite, null, HandleInheritability.None, true))
                    using (var view = mm.CreateViewAccessor(0, f.Length, MemoryMappedFileAccess.ReadWrite))
                    {
                        view.WriteArray(offset, payload, 0, payload.Length);
                        view.Flush();
                    }
                }
                else
                {
                    if (mode == "overwrite")
                    {
                        var intermediate = new byte[payload.Length];
                        for (int j = 0; j < payload.Length; ++j) intermediate[j] = (byte)~payload[j];
                        f.Position = offset;
                        f.Write(intermediate, 0, intermediate.Length);
                    }
                    f.Position = offset;
                    f.Write(payload, 0, payload.Length);
                }
                f.Flush(true);
            }
        }
        Console.WriteLine("writer complete " + args[0]);
        return 0;
    }
}
