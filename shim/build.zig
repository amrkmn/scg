const builtin = @import("builtin");
const std = @import("std");
const CrossTarget = std.Target.Query;

// Usage:
//   zig build -Dtarget=<target> --release=small -Dstrip=true
// Supported targets:
//   x86-windows-gnu
//   x86_64-windows-gnu
//   aarch64-windows-gnu
//   (*-windows-msvc targets are also supported when MSVC libs are present)
// Supported optimization levels:
//   debug
//   safe
//   fast
//   small

const required_version = std.SemanticVersion.parse("0.17.0") catch unreachable;
const compatible = builtin.zig_version.order(required_version) != .lt;

const VersionInfo = struct {
    ver: []const u8,
    parts: [4]u16,
    features: []const u8,
};

fn parseVersionFile(data: []const u8) ?VersionInfo {
    const nl = std.mem.indexOfScalar(u8, data, '\n') orelse return null;
    const ver = std.mem.trim(u8, data[0..nl], " \t\r");
    if (ver.len == 0) return null;

    const rest = std.mem.trimEnd(u8, data[nl + 1 ..], " \t\r\n");
    if (std.mem.indexOfScalar(u8, rest, '\n') != null) return null;
    const features = std.mem.trimStart(u8, rest, " \t\r");

    var parts: [4]u16 = .{ 0, 0, 0, 0 };
    var part_count: usize = 0;
    var ver_it = std.mem.splitScalar(u8, ver, '.');
    while (ver_it.next()) |part| {
        if (part_count >= 4 or part.len == 0) return null;
        for (part) |ch| {
            if (ch < '0' or ch > '9') return null;
        }
        parts[part_count] = std.fmt.parseInt(u16, part, 10) catch return null;
        part_count += 1;
    }

    if (features.len > 0) {
        var tok_it = std.mem.splitScalar(u8, features, ' ');
        while (tok_it.next()) |tok| {
            if (tok.len == 0) return null;
            if (tok[0] < 'a' or tok[0] > 'z') return null;
            for (tok[1..]) |ch| {
                const ok = (ch >= 'a' and ch <= 'z') or (ch >= '0' and ch <= '9') or ch == '-';
                if (!ok) return null;
            }
        }
    }

    return .{
        .ver = ver,
        .parts = parts,
        .features = features,
    };
}

pub fn build(b: *std.Build) void {
    if (!compatible) {
        std.log.err("Unsupported Zig compiler version", .{});
        std.process.exit(1);
    }

    const optimize = b.standardOptimizeOption(.{});
    const target = b.standardTargetOptions(.{ .default_target = CrossTarget{
        .os_tag = .windows,
        .cpu_arch = .x86_64,
        .abi = .gnu,
    } });
    const strip = b.option(bool, "strip", "Strip debug symbols from the executable") orelse false;

    if (target.result.os.tag != .windows or (target.result.abi != .gnu and target.result.abi != .msvc)) {
        std.log.err("Only *-windows-gnu and *-windows-msvc targets are supported", .{});
        std.process.exit(1);
    }

    const version_info = parseVersionFile(@embedFile("version")) orelse {
        std.log.err("Invalid 'version' file (expected version line and feature line)", .{});
        std.process.exit(1);
    };

    const comments = if (version_info.features.len > 0)
        b.fmt("Features: {s}", .{version_info.features})
    else
        "Features:";

    const rc_content = b.fmt(
        \\#define VS_VERSION_INFO     1
        \\#define VS_FFI_FILEFLAGSMASK 0x0000003FL
        \\#define VOS_NT_WINDOWS32    0x00040004L
        \\#define VFT_APP             0x00000001L
        \\#define VFT2_UNKNOWN        0x00000000L
        \\
        \\VS_VERSION_INFO VERSIONINFO
        \\ FILEVERSION    {d},{d},{d},{d}
        \\ PRODUCTVERSION {d},{d},{d},{d}
        \\ FILEFLAGSMASK  VS_FFI_FILEFLAGSMASK
        \\ FILEFLAGS      0
        \\ FILEOS         VOS_NT_WINDOWS32
        \\ FILETYPE       VFT_APP
        \\ FILESUBTYPE    VFT2_UNKNOWN
        \\BEGIN
        \\  BLOCK "StringFileInfo"
        \\  BEGIN
        \\    BLOCK "040904b0"
        \\    BEGIN
        \\      VALUE "FileVersion",      "{s}"
        \\      VALUE "ProductVersion",   "{s}"
        \\      VALUE "ProductName",      "Scoop Shim Ex"
        \\      VALUE "CompanyName",      "Scoop contributors"
        \\      VALUE "LegalCopyright",   "Copyright (c) 2013-present Scoop contributors"
        \\      VALUE "Comments",         "{s}"
        \\      VALUE "OriginalFilename", "shim.exe"
        \\    END
        \\  END
        \\  BLOCK "VarFileInfo"
        \\  BEGIN
        \\    VALUE "Translation", 0x0409, 1200
        \\  END
        \\END
        \\
        \\1 24 "shim.manifest"
        \\
    , .{
        version_info.parts[0],
        version_info.parts[1],
        version_info.parts[2],
        version_info.parts[3],
        version_info.parts[0],
        version_info.parts[1],
        version_info.parts[2],
        version_info.parts[3],
        version_info.ver,
        version_info.ver,
        comments,
    });

    const wf = b.addWriteFiles();
    _ = wf.add("shim.rc", rc_content);
    _ = wf.addCopyFile(b.path("shim.manifest"), "shim.manifest");

    const exe = b.addExecutable(.{
        .name = "shim",
        .root_module = b.createModule(.{
            .target = target,
            .optimize = optimize,
            .strip = strip,
            .root_source_file = b.path("shim.zig"),
            .single_threaded = true,
            .error_tracing = false,
        }),
    });

    // The suite asserts the console subsystem, so pin it rather than let linker inference decide.
    exe.subsystem = .console;

    // Drops frame pointers only; a Debug/ReleaseSafe panic would mask the target's exit code.
    exe.root_module.omit_frame_pointer = true;

    // Reduce stack reservation from default 1MB to 64KB
    exe.stack_size = 65536;

    exe.root_module.addCSourceFiles(.{
        .root = wf.getDirectory(),
        .files = &.{"shim.rc"},
    });
    exe.step.dependOn(&wf.step);

    exe.root_module.linkSystemLibrary("shell32", .{});

    const install = b.addInstallFile(exe.getEmittedBin(), "bin/shim.exe");
    b.getInstallStep().dependOn(&install.step);
}
