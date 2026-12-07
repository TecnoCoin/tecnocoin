monero_add_executable(tecnocoin_genesis_tool
  main.cpp)

target_link_libraries(tecnocoin_genesis_tool
  LINK_PRIVATE
    cryptonote_core
    cryptonote_basic
    device
    ringct
    epee
    ${CMAKE_THREAD_LIBS_INIT})

set_property(TARGET tecnocoin_genesis_tool
  PROPERTY
  OUTPUT_NAME "tecnocoin-genesis-tool")
