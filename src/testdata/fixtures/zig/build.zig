const std = @import("std");

pub fn build(b: *std.Build) void {
    const tests = b.addTest(.{ .root_module = b.createModule(.{
        .root_source_file = b.path("src/shop.zig"),
        .target = b.standardTargetOptions(.{}),
    }) });
    b.step("test", "Run the tests").dependOn(&b.addRunArtifact(tests).step);
}
