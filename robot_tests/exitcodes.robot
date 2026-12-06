*** Settings ***
Library             OperatingSystem
Library             supporting.py

Test Template       Verify exitcodes


*** Test Cases ***    EXITCODE    COMMAND
General failure of rcc command    1    build/rcc crapiti -h --controller citests
Help for rcc internal subcommand    0    build/rcc internal -h --controller citests
Run rcc config settings    0    build/rcc config settings --controller citests
Run rcc tutorial    0    build/rcc tutorial --controller citests


*** Keywords ***
Verify exitcodes
    [Arguments]    ${exitcode}    ${command}
    ${code}    ${output}    ${error}=    Run and return code output error    ${command}
    Log    <b>STDOUT</b><pre>${output}</pre>    html=yes
    Log    <b>STDERR</b><pre>${error}</pre>    html=yes
    Should be equal as strings    ${exitcode}    ${code}
