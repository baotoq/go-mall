import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  reactCompiler: true,
  // Each E2E profile starts with clean dev compiler state.
  ...(process.env.GOMALL_E2E_OWNED_STACK === "1"
    ? { experimental: { turbopackFileSystemCacheForDev: false } }
    : {}),
};

export default nextConfig;
