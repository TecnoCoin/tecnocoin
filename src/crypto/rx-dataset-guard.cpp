// TecnoCoin: keep the RandomX dataset optional.
//
// randomx_alloc_dataset() is C++ underneath and throws std::bad_alloc when the
// machine cannot hold the 2 GB dataset. That exception crossed the C boundary
// in rx-slow-hash.c and killed the whole daemon the moment mining started, so a
// PC with less than about 2.5 GB free lost its node instead of mining slowly.
//
// This wrapper turns that failure into a NULL return, which rx-slow-hash.c
// already handles by hashing in light mode. Light mode computes the same hashes
// for the same blocks: only the speed differs, so the chain, the proof of work,
// the difficulty and the block format are untouched.

#include <cstddef>
#include <cstdio>
#include "randomx.h"

#ifdef _WIN32
#include <windows.h>
#endif

extern "C" {

randomx_dataset* rx_alloc_dataset_guarded(randomx_flags flags)
{
  try
  {
    return randomx_alloc_dataset(flags);
  }
  catch (...)
  {
    return NULL;
  }
}

// Free physical memory in MB, or 0 when this platform cannot report it.
size_t rx_free_memory_mb(void)
{
#ifdef _WIN32
  MEMORYSTATUSEX status;
  status.dwLength = sizeof(status);
  if (GlobalMemoryStatusEx(&status))
    return (size_t)(status.ullAvailPhys / (1024ull * 1024ull));
  return 0;
#elif defined(__linux__)
  FILE* f = fopen("/proc/meminfo", "r");
  if (!f)
    return 0;
  char line[256];
  size_t mb = 0;
  while (fgets(line, sizeof(line), f))
  {
    unsigned long long kb = 0;
    if (sscanf(line, "MemAvailable: %llu kB", &kb) == 1)
    {
      mb = (size_t)(kb / 1024ull);
      break;
    }
  }
  fclose(f);
  return mb;
#else
  return 0;
#endif
}

} // extern "C"
