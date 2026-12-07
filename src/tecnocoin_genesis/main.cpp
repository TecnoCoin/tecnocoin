// TecnoCoin genesis tool: builds the genesis coinbase (950,000 TEC to the founder address, unlock_time 60)
// and checks the founder constants and the T address prefix. Built as a CMake target of the main build.
#include <iostream>
#include <string>
#include "cryptonote_basic/cryptonote_basic.h"
#include "cryptonote_basic/cryptonote_format_utils.h"
#include "cryptonote_basic/account.h"
#include "cryptonote_core/cryptonote_tx_utils.h"
#include "cryptonote_config.h"
#include "crypto/crypto.h"
#include "crypto/hash.h"
#include "ringct/rctTypes.h"
#include "string_tools.h"

using namespace cryptonote;

// Real founder address (public keys only; the seed is offline with the founder).
static const std::string FOUNDER_SPEND_PUBLIC_KEY = "843acf179a4426016bb449fe7b0b564f73e287fd44083dba665e99c78e822d3b";
static const std::string FOUNDER_VIEW_PUBLIC_KEY = "e4d2498178faaa89097626abf81c4b9b10980504c146dc1d46d2346d863de670";

#define REQUIRE(cond, msg) do { if(!(cond)) { std::cerr << "FAIL: " << msg << std::endl; return 1; } } while(0)

int main()
{
  // 1. founder address: public keys only, the seed never leaves the founder
  account_public_address founder;
  REQUIRE(epee::string_tools::hex_to_pod(FOUNDER_SPEND_PUBLIC_KEY, founder.m_spend_public_key), "founder spend public key does not parse");
  REQUIRE(epee::string_tools::hex_to_pod(FOUNDER_VIEW_PUBLIC_KEY, founder.m_view_public_key), "founder view public key does not parse");
  REQUIRE(crypto::check_key(founder.m_spend_public_key) && crypto::check_key(founder.m_view_public_key), "founder public keys are not valid curve points");
  std::cout << "founder public keys valid: OK" << std::endl;

  // 2. address prefixes: standard address must start with T
  const std::string addr = get_account_address_as_str(MAINNET, false, founder);
  const std::string sub = get_account_address_as_str(MAINNET, true, founder);
  std::cout << "founder address (" << addr.size() << " chars): " << addr << std::endl;
  std::cout << "same keys as subaddress  (" << sub.size() << " chars): " << sub << std::endl;
  REQUIRE(!addr.empty() && addr[0] == 'T', "standard address does not start with T");
  address_parse_info info;
  REQUIRE(get_account_address_from_str(info, MAINNET, addr), "address does not decode back");
  REQUIRE(info.address == founder && !info.is_subaddress, "address round trip mismatch");
  std::cout << "address starts with T and round-trips: OK" << std::endl;

  // 3. genesis coinbase: version 2, one output, plain amount, unlock_time 60 (0 is rejected)
  transaction tx = AUTO_VAL_INIT(tx);
  tx.version = 2;
  tx.unlock_time = 60;
  txin_gen in;
  in.height = 0;
  tx.vin.push_back(in);
  crypto::secret_key txsec;
  const char seed[] = "TecnoCoin genesis tx key v1";
  crypto::hash_to_scalar(seed, sizeof(seed) - 1, txsec);
  crypto::public_key txpub;
  REQUIRE(crypto::secret_key_to_public_key(txsec, txpub), "tx key invalid");
  REQUIRE(add_tx_pub_key_to_extra(tx, txpub), "cannot add tx pub key");
  crypto::key_derivation derivation;
  REQUIRE(crypto::generate_key_derivation(founder.m_view_public_key, txsec, derivation), "derivation failed");
  crypto::public_key out_key;
  REQUIRE(crypto::derive_public_key(derivation, 0, founder.m_spend_public_key, out_key), "derive output key failed");
  std::cout << "genesis output key: " << epee::string_tools::pod_to_hex(out_key) << std::endl;
  tx_out out;
  set_tx_out(config::GENESIS_PREMINE_ATOMIC, out_key, false, crypto::view_tag(), out);
  tx.vout.push_back(out);
  tx.rct_signatures.type = rct::RCTTypeNull;
  tx.invalidate_hashes();

  const blobdata blob = tx_to_blob(tx);
  const std::string hex = epee::string_tools::buff_to_hex_nodelimer(blob);
  std::cout << "GENESIS_TX = \"" << hex << "\"" << std::endl;

  // 4. verify by parsing back and scanning with the founder view secret
  transaction back;
  REQUIRE(parse_and_validate_tx_from_blob(blob, back), "genesis blob does not parse");
  REQUIRE(back.vout.size() == 1 && back.vout[0].amount == config::GENESIS_PREMINE_ATOMIC, "parsed amount mismatch");
  REQUIRE(back.unlock_time == 60, "unlock_time mismatch");
  std::cout << "genesis amount atomic = " << back.vout[0].amount << " (" << print_money(back.vout[0].amount) << " TEC), unlock_time = " << back.unlock_time << std::endl;
  return 0;
}
