// Bit-exact uint64 simulation of TecnoCoin emission: get_block_reward (100% to the miner) + 950,000 TEC genesis premine.
// Build: g++ -O2 -o emission_sim emission_sim.cpp && ./emission_sim
#include <cstdint>
#include <cstdio>
int main()
{
  const uint64_t MONEY_SUPPLY = 1900000000000000000ULL;   // 19,000,000 * 10^11
  const uint64_t GENESIS = 95000000000000000ULL;           // 950,000 * 10^11
  const uint64_t DIVISOR = 5200000ULL;                     // EMISSION_DIVISOR_PER_BLOCK
  const uint64_t BLOCKS_PER_YEAR = 365ULL * 24 * 120;      // 30 s blocks
  uint64_t gen = GENESIS, blocks = 0, miner = 0, maxgen = gen;
  const int yrs[] = {1, 2, 5, 10, 20, 40};
  int yi = 0;
  double at_year[6] = {0};
  while (true)
  {
    uint64_t base = (gen >= MONEY_SUPPLY) ? 0 : (MONEY_SUPPLY - gen) / DIVISOR;
    if (base == 0) break;
    uint64_t m = base;               // whole block reward goes to the miner
    if (gen + base < gen || gen + base > MONEY_SUPPLY) { printf("OVERFLOW PAST CAP at block %llu\n", (unsigned long long)blocks); return 1; }
    gen += base; miner += m; blocks++;
    if (gen > maxgen) maxgen = gen;
    if (yi < 6 && blocks == (uint64_t)yrs[yi] * BLOCKS_PER_YEAR) { at_year[yi] = gen / 1e11; yi++; }
  }
  printf("MONEY_SUPPLY atomic   : %llu\n", (unsigned long long)MONEY_SUPPLY);
  printf("uint64 max            : %llu\n", (unsigned long long)UINT64_MAX);
  printf("genesis atomic        : %llu\n", (unsigned long long)GENESIS);
  printf("blocks until reward=0 : %llu (%.2f years at 30s)\n", (unsigned long long)blocks, blocks * 30.0 / 31557600.0);
  printf("final generated       : %llu = %.5f TEC\n", (unsigned long long)gen, gen / 1e11);
  printf("cap - generated       : %llu atomic units (dust)\n", (unsigned long long)(MONEY_SUPPLY - gen));
  printf("max generated <= cap  : %s\n", maxgen <= MONEY_SUPPLY ? "True" : "False");
  printf("miner total TEC       : %.5f\n", miner / 1e11);
  printf("miner total + genesis : %.5f TEC\n", (miner + GENESIS) / 1e11);
  printf("mined share of cap    : %.6f (expected 18,050,000 / 19,000,000 = 0.950000)\n", (double)miner / (double)MONEY_SUPPLY);
  for (int i = 0; i < 6; i++)
    if (at_year[i] > 0) printf("after %2d years: %.2f TEC total (%.1f%% of 19M cap)\n", yrs[i], at_year[i], at_year[i] / 190000.0);
  return 0;
}
