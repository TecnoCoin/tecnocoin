// Runs the real next_difficulty() with TecnoCoin parameters against a simulated miner population
// (exponential block times, constant hashrate with step changes) and prints average block time per chunk.
#include <cstdio>
#include <vector>
#include <random>
#include <cmath>
#include "cryptonote_basic/difficulty.h"
#include "cryptonote_config.h"

int main()
{
  using cryptonote::difficulty_type;
  std::mt19937_64 rng(12345);
  std::vector<uint64_t> ts;
  std::vector<difficulty_type> cd;
  ts.push_back(1764720000); cd.push_back(1); // genesis
  double now = 1764720000;
  const size_t N = 24000;
  const size_t keep = DIFFICULTY_BLOCKS_COUNT;
  printf("DIFFICULTY_TARGET_V2=%d DIFFICULTY_WINDOW=%d DIFFICULTY_LAG=%d DIFFICULTY_CUT=%d\n", DIFFICULTY_TARGET_V2, DIFFICULTY_WINDOW, DIFFICULTY_LAG, DIFFICULTY_CUT);
  double chunk_start = now; size_t chunk_blocks = 0; 
  for (size_t h = 1; h <= N; ++h)
  {
    // hashrate (hashes/s): 2000 for first 8000 blocks, x5 until block 16000, then x0.25
    double hr = h <= 8000 ? 2000.0 : (h <= 16000 ? 10000.0 : 2500.0);
    size_t from = ts.size() > keep ? ts.size() - keep : 0;
    std::vector<uint64_t> t(ts.begin() + from, ts.end());
    std::vector<difficulty_type> c(cd.begin() + from, cd.end());
    difficulty_type d = cryptonote::next_difficulty(t, c, DIFFICULTY_TARGET_V2);
    double mean = d.convert_to<double>() / hr;
    std::exponential_distribution<double> ex(1.0 / mean);
    now += ex(rng);
    ts.push_back((uint64_t)now);
    cd.push_back(cd.back() + d);
    chunk_blocks++;
    if (h % 2000 == 0)
    {
      printf("blocks %5zu-%5zu hashrate %6.0f H/s  avg block time %.2f s  (difficulty now %s)\n", h - 1999, h, hr, (now - chunk_start) / chunk_blocks, cryptonote::hex(d).c_str());
      chunk_start = now; chunk_blocks = 0;
    }
  }
  return 0;
}
