monero_add_executable(tecnocoin_difficulty_sim
  main.cpp)

target_link_libraries(tecnocoin_difficulty_sim
  LINK_PRIVATE
    cryptonote_basic
    epee
    ${CMAKE_THREAD_LIBS_INIT})

set_property(TARGET tecnocoin_difficulty_sim
  PROPERTY
  OUTPUT_NAME "tecnocoin-difficulty-sim")
